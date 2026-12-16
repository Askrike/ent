use gpui::{AnyElement, Context, Focusable, FontWeight, SharedString, Window, div, prelude::*, px};

use crate::api::Session;
use crate::store::sessions_of;
use crate::theme::{ActiveTheme, Theme};
use crate::time::ago;
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

fn page(id: &'static str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div().id(id).size_full().overflow_y_scroll().bg(theme.page)
}

fn card(theme: &Theme) -> gpui::Div {
    ui::grouped(theme)
}

impl Workspace {
    fn session_row(&self, session: &Session, index: usize, show_sandbox: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let state = if self.store.read(cx).session_needs_you(session) {
            Some(("Needs you", theme.warning))
        } else if session.working {
            Some(("Working", theme.link))
        } else {
            None
        };
        let route = Route::Session(session.sandbox_id.clone(), session.id.clone());
        let detail: SharedString = if !session.last_message.trim().is_empty() {
            session.last_message.lines().next().unwrap_or_default().to_string().into()
        } else {
            session.last_prompt.lines().next().unwrap_or_default().to_string().into()
        };
        div()
            .id(SharedString::from(format!("session-row-{index}-{}", session.id)))
            .px_2()
            .py_2()
            .rounded(px(8.))
            .flex()
            .items_center()
            .gap_3()
            .cursor_pointer()
            .hover(|s| s.bg(theme.hover))
            .on_click(cx.listener(move |this, _, window, cx| this.open_session_route(route.clone(), window, cx)))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(div().truncate().text_size(px(13.5)).text_color(theme.text).child(session.display_title().to_string()))
                    .child(
                        div()
                            .flex()
                            .gap_1p5()
                            .text_size(px(12.))
                            .text_color(theme.faint)
                            .when(show_sandbox, |d| d.child(session.sandbox_name.clone()).child("·"))
                            .child(ago(&session.updated_at))
                            .when(!detail.is_empty(), |d| d.child("·").child(div().min_w_0().truncate().child(detail))),
                    ),
            )
            .when_some(state, |d, (label, color)| d.child(ui::chip(label, color)))
            .into_any_element()
    }

    fn open_session_route(&mut self, route: Route, window: &mut Window, cx: &mut Context<Self>) {
        if let Route::Session(a, b) = route {
            self.open_session(a, b, window, cx);
        }
    }

    pub fn render_home(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let attention: Vec<Session> = store.needs_you().into_iter().cloned().collect();
        let recent: Vec<Session> = store.sessions.iter().filter(|s| !s.archived && !store.session_needs_you(s)).take(8).cloned().collect();
        let logins = store.logins.clone();
        let loaded = store.loaded || store.has_cached_data();
        let choice = self.home_sandbox_choice(cx);
        let pick = self.model_pick(cx);
        let boot_note = choice.as_ref().and_then(|(key, label)| match crate::store::SessionTarget::parse(key) {
            crate::store::SessionTarget::Stopped(_) => Some(format!("{} is stopped. It starts when you send.", label.trim_end_matches(" (stopped)"))),
            crate::store::SessionTarget::New => Some(match crate::store::first_sandbox_price(&store.sizes) {
                Some(price) => format!("You have no sandbox yet. A small one ({price}) is created when you send."),
                None => "You have no sandbox yet. A small one is created when you send.".to_string(),
            }),
            _ => None,
        });
        let has_text = !self.home_composer.read(cx).text().trim().is_empty();
        let focused = self.home_composer.read(cx).focus_handle(cx).is_focused(window);
        let composer = div()
            .w_full()
            .rounded(px(14.))
            .border_1()
            .border_color(if focused { theme.focus_ring } else { theme.border_strong })
            .bg(theme.surface)
            .shadow_sm()
            .px_4()
            .pt_3p5()
            .pb_3()
            .flex()
            .flex_col()
            .gap_3()
            .child(div().min_h(px(60.)).text_size(px(15.)).line_height(px(22.)).text_color(theme.text).child(self.home_composer.clone()))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0().flex().flex_wrap().gap_2().child(
                        ui::picker("home-sandbox", Some(Icon::Sandbox), choice.as_ref().map(|(_, name)| name.clone()).unwrap_or_else(|| "No sandbox available".into()), "", &theme)
                            .on_click(cx.listener(|this, _, _, cx| this.cycle_home_sandbox(cx))),
                    )
                    .child(ui::picker("home-model", Some(Icon::Bot), pick.models[pick.model].1.clone(), "", &theme).on_click(cx.listener(|this, _, _, cx| this.cycle_home_model(false, cx))))
                    .child(ui::picker("home-subagents", None, pick.subagents[pick.subagent].1.clone(), "", &theme).on_click(cx.listener(|this, _, _, cx| this.cycle_home_model(true, cx)))))
                    .child(div().flex_none().text_size(px(12.)).text_color(theme.faint).child("Return to start"))
                    .child(
                        div()
                            .id("home-send")
                            .flex_none().size(px(28.))
                            .rounded(px(8.))
                            .flex()
                            .items_center()
                            .justify_center()
                            .bg(if has_text { theme.accent } else { theme.field })
                            .when(has_text, |d| d.cursor_pointer().hover(|s| s.opacity(0.85)))
                            .child(ui::icon(Icon::ArrowUp, 15., if has_text { theme.accent_text } else { theme.faint }))
                            .on_click(cx.listener(|this, _, window, cx| this.start_from_home(window, cx))),
                    ),
            );
        let mut body = div()
            .w_full()
            .max_w(px(680.))
            .mx_auto()
            .px_8()
            .pt(px(120.))
            .pb_12()
            .flex()
            .flex_col()
            .gap_8()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_5()
                    .child(div().text_center().text_size(px(24.)).line_height(px(30.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("What should Claude work on?"))
                    .child(composer)
                    .when_some(boot_note, |d, note| d.child(div().text_center().text_size(px(12.5)).text_color(theme.muted).child(note))),
            );
        if !attention.is_empty() || !logins.is_empty() {
            let mut list = div().flex().flex_col();
            for (i, session) in attention.iter().enumerate() {
                list = list.child(self.session_row(session, i, true, cx));
            }
            for (i, login) in logins.iter().enumerate() {
                let route = Route::Sandbox(login.sandbox_id.clone());
                list = list.child(
                    div()
                        .id(("login-row", i))
                        .h(px(36.))
                        .px_2()
                        .flex()
                        .items_center()
                        .gap_3()
                        .rounded(px(8.))
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover))
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate_public(route.clone(), window, cx)))
                        .child(ui::icon(Icon::Key, 14., theme.warning))
                        .child(div().flex_1().text_size(px(13.5)).text_color(theme.text).child(format!("Claude asks you to sign in to {}", login.site)))
                        .child(div().text_size(px(12.)).text_color(theme.faint).child(login.sandbox_name.clone())),
                );
            }
            body = body.child(div().flex().flex_col().gap_1p5().child(div().px_2().child(ui::section_label("Needs you", cx))).child(list));
        }
        let mut list = div().flex().flex_col();
        if recent.is_empty() {
            list = list.child(div().px_2().text_size(px(13.)).text_color(theme.faint).child(if loaded { "No sessions yet. Describe a task above and press Return: Claude starts working on it." } else { "Loading…" }));
        }
        for (i, session) in recent.iter().enumerate() {
            list = list.child(self.session_row(session, i, true, cx));
        }
        body = body.child(div().flex().flex_col().gap_1p5().child(div().px_2().child(ui::section_label("Recent", cx))).child(list));
        page("home", &theme).child(body)
    }

    pub fn navigate_public(&mut self, route: Route, window: &mut Window, cx: &mut Context<Self>) {
        match route {
            Route::Session(a, b) => self.open_session(a, b, window, cx),
            other => {
                self.route = other;
                cx.notify();
            }
        }
    }

    pub fn render_sandbox(&mut self, id: &str, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        self.ensure_sandbox_ui(id, cx);
        let store = self.store.read(cx);
        let Some(sandbox) = store.sandbox(id).cloned() else {
            return page("sandbox-missing", &theme).child(ui::empty_state("Sandbox not found", "It may have been deleted.", None, cx)).into_any_element();
        };
        let sessions: Vec<Session> = sessions_of(&store.sessions, id).into_iter().cloned().collect();
        let logins: Vec<_> = store.logins.iter().filter(|l| l.sandbox_id == id).cloned().collect();
        let busy = sandbox.busy() || store.busy.contains(id);
        let running = sandbox.running();
        let mut body = self.sandbox_header(&sandbox, cx);
        if self.sandbox_ui.tab != crate::sandbox_page::SandboxTab::Overview {
            body = body.child(self.sandbox_tab(&sandbox, window, cx));
            return page("sandbox", &theme).child(body).into_any_element();
        }
        body = self.sandbox_overview_top(body, &sandbox, cx);
        if !logins.is_empty() {
            let mut list = card(&theme);
            for (i, login) in logins.into_iter().enumerate() {
                let store_entity = self.store.clone();
                let (l1, l2) = (login.clone(), login.clone());
                let s2 = store_entity.clone();
                list = list.child(
                    div()
                        .px_4()
                        .py_3()
                        .flex()
                        .items_center()
                        .gap_3()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .child(
                            div()
                                .flex_1()
                                .flex()
                                .flex_col()
                                .child(div().text_size(px(13.5)).text_color(theme.text).child(format!("Claude asks you to sign in to {}", login.site)))
                                .when(!login.reason.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(login.reason.clone()))),
                        )
                        .child(button(("sb-login-here", i), if login.state == "signing_in" { "I've signed in" } else { "Sign in on the desktop" }).primary().small().on_click(move |_, _, cx| {
                            let action = if l1.state == "signing_in" { "done" } else { "here" };
                            store_entity.update(cx, |store, cx| {
                                store.answer_login(l1.clone(), action, cx);
                                if action == "here" {
                                    cx.emit(crate::store::StoreEvent::ShowDesktop(l1.sandbox_id.clone()));
                                }
                            });
                        }))
                        .child(button(("sb-login-decline", i), "Decline").ghost().small().on_click(move |_, _, cx| {
                            s2.update(cx, |store, cx| store.answer_login(l2.clone(), "decline", cx));
                        })),
                );
            }
            body = body.child(div().flex().flex_col().gap_2p5().child(ui::group_title("Sign-in requests", cx)).child(list));
        }
        body = body.child(
            div().flex().flex_col().gap_2p5().child(ui::group_title("Sessions", cx)).child(if sessions.is_empty() {
                card(&theme)
                    .p_5()
                    .text_size(px(13.))
                    .text_color(theme.faint)
                    .child(if running { "No Claude sessions in this sandbox yet." } else if busy { "Sessions show up once the sandbox is running." } else { "Start the sandbox to see its sessions." })
                    .into_any_element()
            } else {
                let mut list = card(&theme).p_1();
                for (i, session) in sessions.iter().enumerate() {
                    list = list.child(self.session_row(session, i, false, cx));
                }
                list.into_any_element()
            }),
        );
        body = self.sandbox_overview_rest(body, &sandbox, cx);
        page("sandbox", &theme).child(body).into_any_element()
    }
}
