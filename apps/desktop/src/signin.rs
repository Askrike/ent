use std::time::{Duration, Instant};

use gpui::{
    App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString, Subscription,
    Task, Window, div, prelude::*, px,
};
use serde_json::json;

use crate::api::{self, Client, DeviceCode, DevicePoll, Status};
use crate::input::{InputEvent, TextInput};
use crate::settings::{TokenOrigin, cli_config};
use crate::theme::{ActiveTheme, MONO_FONT};
use crate::ui::{self, Icon, button};

pub enum SignInEvent {
    SignedIn { client: Client, origin: TokenOrigin },
    Back,
}

#[derive(Clone)]
enum Phase {
    Idle,
    Checking,
    Waiting { user_code: SharedString, verify_url: String },
}

pub struct SignIn {
    server: Entity<TextInput>,
    phase: Phase,
    error: Option<SharedString>,
    notice: Option<SharedString>,
    task: Option<Task<()>>,
    back: Option<SharedString>,
    adding: bool,
    _subscription: Subscription,
}

impl EventEmitter<SignInEvent> for SignIn {}

fn device_name() -> String {
    let host = std::env::var("HOSTNAME")
        .ok()
        .or_else(|| std::env::var("COMPUTERNAME").ok())
        .or_else(|| std::fs::read_to_string("/etc/hostname").ok().map(|h| h.trim().to_string()))
        .filter(|h| !h.is_empty())
        .unwrap_or_else(|| "this computer".into());
    format!("Desktop app on {host}")
}

impl SignIn {
    pub fn new(server: String, notice: Option<String>, back: Option<String>, adding: bool, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let initial = if server.is_empty() && !adding { cli_config().map(|c| c.url).unwrap_or_default() } else { server };
        let input = cx.new(|cx| {
            let mut input = TextInput::new(cx, "ent.example.com");
            input.set_text(initial, cx);
            input
        });
        let subscription = cx.subscribe_in(&input, window, |this: &mut Self, _, event, _, cx| {
            match event {
                InputEvent::Submit => this.start_browser(cx),
                InputEvent::Cancel if this.back.is_some() && matches!(this.phase, Phase::Idle) => cx.emit(SignInEvent::Back),
                _ => {}
            }
        });
        input.read(cx).focus_handle(cx).focus(window, cx);
        Self { server: input, phase: Phase::Idle, error: None, notice: notice.map(Into::into), task: None, back: back.map(Into::into), adding, _subscription: subscription }
    }

    fn server_url(&self, cx: &App) -> String {
        api::normalize_server(self.server.read(cx).text())
    }

    fn start_browser(&mut self, cx: &mut Context<Self>) {
        let base = self.server_url(cx);
        if base.is_empty() {
            self.error = Some("Enter the address of your ent server.".into());
            cx.notify();
            return;
        }
        self.error = None;
        self.phase = Phase::Checking;
        cx.notify();
        let name = device_name();
        let start = cx.background_executor().spawn({
            let base = base.clone();
            async move {
                let status: Status = api::public_get(&base, "/api/v1/status")?;
                if status.setup_required {
                    return Err(api::ApiError { status: 0, message: "This server is not set up yet. Open it in a browser first.".into(), link: None, fits: None });
                }
                let base = if status.base_url.is_empty() { base } else { status.base_url.trim_end_matches('/').to_string() };
                let code: DeviceCode = api::public_post(&base, "/api/v1/auth/device", &json!({ "name": name }))?;
                Ok((base, code))
            }
        });
        self.task = Some(cx.spawn(async move |this, cx| {
            let (base, code) = match start.await {
                Ok(found) => found,
                Err(error) => {
                    this.update(cx, |this, cx| this.fail(error.message, cx)).ok();
                    return;
                }
            };
            cx.update(|cx| cx.open_url(&code.verify_url));
            this.update(cx, |this, cx| {
                this.server.update(cx, |input, cx| input.set_text(base.clone(), cx));
                this.phase = Phase::Waiting { user_code: code.user_code.clone().into(), verify_url: code.verify_url.clone() };
                cx.notify();
            })
            .ok();
            let interval = Duration::from_millis(code.interval_ms.clamp(1000, 5000));
            let deadline = Instant::now() + Duration::from_secs(600);
            loop {
                cx.background_executor().timer(interval).await;
                if Instant::now() > deadline {
                    this.update(cx, |this, cx| this.fail("The sign-in code expired. Try again.".into(), cx)).ok();
                    return;
                }
                let poll_base = base.clone();
                let device = code.code.clone();
                let poll = cx
                    .background_executor()
                    .spawn(async move { api::public_post::<_, DevicePoll>(&poll_base, "/api/v1/auth/device/poll", &json!({ "code": device })) })
                    .await;
                match poll {
                    Ok(p) if p.status == "approved" && !p.token.is_empty() => {
                        let client = Client::new(&base, &p.token);
                        this.update(cx, |this, cx| {
                            this.phase = Phase::Idle;
                            cx.emit(SignInEvent::SignedIn { client, origin: TokenOrigin::Browser });
                        })
                        .ok();
                        return;
                    }
                    Ok(p) if p.status == "expired" => {
                        this.update(cx, |this, cx| this.fail("The sign-in code expired. Try again.".into(), cx)).ok();
                        return;
                    }
                    Err(error) if (400..500).contains(&error.status) && error.status != 429 => {
                        this.update(cx, |this, cx| this.fail(error.message, cx)).ok();
                        return;
                    }
                    _ => {}
                }
            }
        }));
    }

    fn use_cli(&mut self, cx: &mut Context<Self>) {
        let Some(config) = cli_config() else { return };
        let base = api::normalize_server(&config.url);
        let client = Client::new(&base, &config.token);
        self.phase = Phase::Checking;
        self.error = None;
        cx.notify();
        let check = cx.background_executor().spawn({
            let client = client.clone();
            async move { client.get::<api::Me>("/api/v1/me") }
        });
        self.task = Some(cx.spawn(async move |this, cx| {
            let result = check.await;
            this.update(cx, |this, cx| match result {
                Ok(_) => {
                    this.phase = Phase::Idle;
                    cx.emit(SignInEvent::SignedIn { client, origin: TokenOrigin::Cli });
                }
                Err(error) => this.fail(format!("The ent CLI's sign-in did not work: {}", error.message), cx),
            })
            .ok();
        }));
    }

    fn fail(&mut self, message: String, cx: &mut Context<Self>) {
        self.phase = Phase::Idle;
        self.error = Some(message.into());
        self.task = None;
        cx.notify();
    }

    fn cancel(&mut self, cx: &mut Context<Self>) {
        self.task = None;
        self.phase = Phase::Idle;
        cx.notify();
    }
}

impl Focusable for SignIn {
    fn focus_handle(&self, cx: &App) -> FocusHandle {
        self.server.read(cx).focus_handle(cx)
    }
}

impl Render for SignIn {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let cli = cli_config();
        let busy = !matches!(self.phase, Phase::Idle);
        let adding = self.adding;
        let back = self.back.clone();
        let card = div()
            .w(px(400.))
            .rounded(px(16.))
            .border_1()
            .border_color(theme.border)
            .bg(theme.surface)
            .shadow_lg()
            .px_8()
            .pt_8()
            .pb_6()
            .flex()
            .flex_col()
            .gap_4()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_2()
                    .pb_2()
                    .child(
                        div()
                            .size(px(56.))
                            .rounded(px(14.))
                            .bg(theme.accent)
                            .shadow_md()
                            .flex()
                            .items_center()
                            .justify_center()
                            .child(ui::icon(Icon::Sandbox, 30., theme.accent_text)),
                    )
                    .child(div().pt_2().text_size(px(22.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(if adding { "Add a server" } else { "Welcome to ent" }))
                    .child(div().text_center().text_size(px(13.)).line_height(px(18.)).text_color(theme.muted).child(if adding {
                        "Sign in to another ent server. The app keeps each server's sign-in, so you can switch between them."
                    } else {
                        "Your sandboxes and Claude sessions, in a fast native window."
                    })),
            )
            .when_some(self.notice.clone(), |d, notice| d.child(div().text_size(px(12.5)).text_color(theme.warning).child(notice)));
        let card = match self.phase.clone() {
            Phase::Waiting { user_code, verify_url } => card
                .child(div().text_size(px(13.)).line_height(px(19.)).text_color(theme.muted).child(format!("Your browser opened {}. Sign in there if it asks, type this code and approve:", api::host_of(&verify_url))))
                .child(
                    div()
                        .py_3()
                        .flex()
                        .justify_center()
                        .rounded(px(10.))
                        .bg(theme.code_bg)
                        .font_family(MONO_FONT)
                        .text_size(px(26.))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(theme.text)
                        .child(user_code),
                )
                .child(div().text_size(px(12.)).text_color(theme.faint).child("Waiting for approval…"))
                .child(
                    div()
                        .flex()
                        .gap_2()
                        .child(button("open-again", "Open the browser again").on_click(move |_, _, cx| cx.open_url(&verify_url)))
                        .child(button("cancel-signin", "Cancel").ghost().on_click(cx.listener(|this, _, _, cx| this.cancel(cx)))),
                ),
            _ => card
                .child(
                    div()
                        .flex()
                        .flex_col()
                        .gap_1p5()
                        .child(ui::section_label("Server", cx))
                        .child(
                            div()
                                .rounded(px(8.))
                                .border_1()
                                .border_color(theme.focus_ring)
                                .bg(theme.app)
                                .px_3()
                                .py_2()
                                .text_size(px(13.5))
                                .line_height(px(20.))
                                .text_color(theme.text)
                                .child(self.server.clone()),
                        ),
                )
                .child(
                    button("signin-browser", if busy { "Connecting…" } else { "Continue in browser" })
                        .primary()
                        .full_width()
                        .shortcut("enter")
                        .disabled(busy)
                        .on_click(cx.listener(|this, _, _, cx| this.start_browser(cx))),
                )
                .when_some(cli, |d, cli| {
                    d.child(
                        div()
                            .flex()
                            .flex_col()
                            .gap_1p5()
                            .child(div().h(px(1.)).bg(theme.border))
                            .child(
                                button("signin-cli", format!("Use the ent CLI's sign-in ({})", api::host_of(&cli.url)))
                                    .full_width()
                                    .disabled(busy)
                                    .on_click(cx.listener(|this, _, _, cx| this.use_cli(cx))),
                            ),
                    )
                })
                .when_some(self.error.clone(), |d, error| d.child(div().text_size(px(12.5)).text_color(theme.danger).child(error)))
                .when_some(back, |d, host| {
                    d.child(
                        button("signin-back", format!("Back to {host}"))
                            .ghost()
                            .full_width()
                            .shortcut("escape")
                            .disabled(busy)
                            .on_click(cx.listener(|_, _, _, cx| cx.emit(SignInEvent::Back))),
                    )
                })
                .child(
                    div()
                        .text_size(px(11.5))
                        .text_center()
                        .text_color(theme.faint)
                        .child("Your sign-in is kept in the system keychain, never in a plain file."),
                ),
        };
        div().size_full().flex().items_center().justify_center().bg(theme.page).child(card)
    }
}
