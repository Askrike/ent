use gpui::{AnyElement, App, Context, Focusable, FontWeight, SharedString, Window, div, prelude::*, px, relative};

use crate::api::{Routine, Session};
use crate::palette::Command;
use crate::store::sessions_of;
use crate::theme::{ActiveTheme, Theme};
use crate::time::{ago, until};
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

const SANDBOX_SESSIONS_SHOWN: usize = 8;

fn page(id: &'static str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div().id(id).size_full().overflow_y_scroll().bg(theme.page)
}

fn column() -> gpui::Div {
    div().w_full().max_w(px(780.)).mx_auto().px_8().pt(px(crate::workspace::TOOLBAR_HEIGHT)).pb_10().flex().flex_col().gap_7()
}

fn card(theme: &Theme) -> gpui::Div {
    ui::grouped(theme)
}

fn large_title(text: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
    div().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(text.into())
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
        let detail: SharedString = crate::plain::session_preview(session).into();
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
        let boot_note = self.boot_note(cx);
        let composer = self.start_composer(window, cx);
        let store = self.store.read(cx);
        let attention: Vec<Session> = store.needs_you().into_iter().cloned().collect();
        let recent: Vec<Session> = store.sessions.iter().filter(|s| !s.archived && !store.session_needs_you(s)).take(8).cloned().collect();
        let logins = store.logins.clone();
        let loaded = store.loaded || store.has_cached_data();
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

    fn boot_note(&self, cx: &App) -> Option<String> {
        let store = self.store.read(cx);
        if !(store.loaded || store.has_cached_data()) {
            return None;
        }
        let choice = self.home_sandbox_choice(cx);
        choice.as_ref().and_then(|(key, label)| match crate::store::SessionTarget::parse(key) {
            crate::store::SessionTarget::Stopped(_) => Some(format!("{} is stopped. It starts when you send.", label.trim_end_matches(" (stopped)"))),
            crate::store::SessionTarget::New => Some(match crate::store::first_sandbox_price(&store.sizes) {
                Some(price) => format!("You have no sandbox yet. A small one ({price}) is created when you send."),
                None => "You have no sandbox yet. A small one is created when you send.".to_string(),
            }),
            _ => None,
        })
    }

    /// The composer that starts a session, shared by Home and the New session page.
    fn start_composer(&mut self, window: &mut Window, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let choice = self.home_sandbox_choice(cx);
        let pick = self.model_pick(cx);
        let store = self.store.read(cx);
        let loaded = store.loaded || store.has_cached_data();
        let models_ready = store.integrations.is_some();
        let has_text = !self.home_composer.read(cx).text().trim().is_empty();
        let focused = self.home_composer.read(cx).focus_handle(cx).is_focused(window);
        div()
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
                    .child(if !loaded {
                        div().flex_1().min_w_0().flex().items_center().h(px(26.)).text_size(px(12.5)).text_color(theme.faint).child("Loading your sandboxes…")
                    } else {
                        div().flex_1().min_w_0().flex().flex_wrap().gap_2().child(
                            ui::picker("home-sandbox", Some(Icon::Sandbox), choice.as_ref().map(|(_, name)| name.clone()).unwrap_or_else(|| "No sandbox available".into()), "", &theme)
                                .on_click(cx.listener(|this, _, _, cx| this.cycle_home_sandbox(cx))),
                        )
                        .when(models_ready, |d| d.child(ui::picker("home-model", Some(Icon::Bot), pick.models[pick.model].1.clone(), "", &theme).on_click(cx.listener(|this, _, _, cx| this.cycle_home_model(false, cx)))))
                        .when(models_ready, |d| d.child(ui::picker("home-subagents", None, pick.subagents[pick.subagent].1.clone(), "", &theme).on_click(cx.listener(|this, _, _, cx| this.cycle_home_model(true, cx)))))
                    })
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
            )
    }

    /// An empty chat: what Ctrl+N opens. Sending starts the session and opens it in place.
    pub fn render_new_session(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let boot_note = self.boot_note(cx);
        let composer = self.start_composer(window, cx);
        let subtitle = self.home_sandbox_choice(cx).map(|(_, name)| name).unwrap_or_default();
        let starting = self.starting.clone();
        let header = div()
            .id("new-session-toolbar")
            .flex_none()
            .h(px(crate::workspace::TOOLBAR_HEIGHT))
            .px_4()
            .flex()
            .items_center()
            .border_b_1()
            .border_color(theme.border)
            .on_click(|event, window, _| {
                if event.click_count() == 2 {
                    window.titlebar_double_click();
                }
            })
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).truncate().child("New session"))
                    .child(div().text_size(px(11.5)).text_color(theme.faint).truncate().child(subtitle)),
            );
        let middle = match starting {
            Some(prompt) => div()
                .flex_1()
                .min_h_0()
                .overflow_hidden()
                .flex()
                .justify_center()
                .px_6()
                .pt_6()
                .child(
                    div()
                        .w_full()
                        .max_w(px(760.))
                        .flex()
                        .flex_col()
                        .gap_3()
                        .child(
                            div().flex().justify_end().child(
                                div()
                                    .max_w(relative(0.85))
                                    .rounded(px(12.))
                                    .bg(theme.user_bg)
                                    .px_4()
                                    .py_2()
                                    .text_size(px(14.))
                                    .line_height(px(21.))
                                    .text_color(theme.text)
                                    .child(prompt),
                            ),
                        )
                        .child(div().text_size(px(13.)).text_color(theme.faint).child("Starting Claude…")),
                ),
            None => div()
                .flex_1()
                .min_h_0()
                .flex()
                .flex_col()
                .items_center()
                .justify_center()
                .gap_2()
                .px_6()
                .child(div().text_size(px(22.)).line_height(px(28.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("What should Claude work on?"))
                .when_some(boot_note, |d, note| d.child(div().text_center().text_size(px(12.5)).text_color(theme.muted).child(note))),
        };
        div()
            .id("new-session")
            .size_full()
            .flex()
            .flex_col()
            .bg(theme.app)
            .child(header)
            .child(middle)
            .when(self.starting.is_none(), |d| d.child(div().flex_none().flex().justify_center().px_6().pb_4().child(div().w_full().max_w(px(760.)).child(composer))))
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

    pub fn render_sandbox(&mut self, id: &str, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let Some(sandbox) = store.any_sandbox(id).cloned() else {
            return page("sandbox-missing", &theme).child(ui::empty_state("Sandbox not found", "It may have been deleted.", None, cx)).into_any_element();
        };
        let sessions: Vec<Session> = sessions_of(&store.sessions, id).into_iter().cloned().collect();
        let listening = store.listening.get(id).cloned().unwrap_or_default();
        let logins: Vec<_> = store.logins.iter().filter(|l| l.sandbox_id == id).cloned().collect();
        let busy = sandbox.busy() || store.busy.contains(id);
        let running = sandbox.running();
        let color = ui::sandbox_state_color(&sandbox.state, cx);
        let admin = store.me.as_ref().is_some_and(|me| me.admin);
        let sid = sandbox.id.clone();
        let info = format!(
            "{} · {} CPU · {} GB memory · {} GB disk{}",
            if sandbox.size.is_empty() { "custom" } else { &sandbox.size },
            sandbox.cpus,
            sandbox.memory_mb / 1024,
            sandbox.disk_gb,
            if sandbox.node_name.is_empty() || !admin { String::new() } else { format!(" · {}", sandbox.node_name) }
        );
        let (a, b, c, d, e, f) = (sid.clone(), sid.clone(), sid.clone(), sid.clone(), sid.clone(), sid.clone());
        let mut body = column()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(div().flex().items_center().gap_2().child(large_title(sandbox.name.clone(), &theme)).child(ui::chip(capitalize(&sandbox.state), color)))
                            .child(div().text_size(px(12.5)).text_color(theme.muted).child(info)),
                    ),
            )
            .child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_2()
                    .when(running, |el| {
                        el.child(button("sb-new-session", "New session").icon(Icon::Plus).primary().shortcut("secondary-n").on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSession, window, cx))))
                            .child(button("sb-terminal", "Terminal").icon(Icon::Terminal).shortcut("secondary-t").on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenTerminal(a.clone()), window, cx))))
                            .child(button("sb-desktop", "Desktop").icon(Icon::Monitor).on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenDesktop(b.clone()), window, cx))))
                            .child(button("sb-stop", "Stop").icon(Icon::Stop).disabled(busy).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StopSandbox(c.clone()), window, cx))))
                    })
                    .when(!running, |el| {
                        el.child(
                            button("sb-start", if busy { "Working…" } else { "Start" }).icon(Icon::Play)
                                .primary()
                                .disabled(busy)
                                .on_click(cx.listener(move |this, _, window, cx| this.run(Command::StartSandbox(d.clone()), window, cx))),
                        )
                    })
                    .child(div().w_full().h(px(0.)))
                    .when(running, |el| {
                        let id = sid.clone();
                        el.child(button("sb-restart", "Restart").icon(Icon::Restart).ghost().disabled(busy).on_click(cx.listener(move |this, _, window, cx| this.run(Command::RestartSandbox(id.clone()), window, cx))))
                    })
                    .child({
                        let id = sid.clone();
                        button("sb-fork", "Fork").icon(Icon::Fork).ghost().on_click(cx.listener(move |this, _, window, cx| this.run(Command::ForkSandbox(id.clone()), window, cx)))
                    })
                    .child({
                        let id = sid.clone();
                        button("sb-template", "Save as template").icon(Icon::Template).ghost().on_click(cx.listener(move |this, _, window, cx| this.run(Command::SaveTemplate(id.clone()), window, cx)))
                    })
                    .child(button("sb-rename", "Rename").icon(Icon::Pencil).ghost().on_click(cx.listener(move |this, _, window, cx| this.run(Command::RenameSandbox(e.clone()), window, cx))))
                    .child({
                        let id = sid.clone();
                        button("sb-delete", "Delete").icon(Icon::Trash).ghost().on_click(cx.listener(move |this, _, window, cx| this.run(Command::DeleteSandbox(id.clone()), window, cx)))
                    }),
            );
        if let Some(stats) = store.stats.get(id).filter(|_| running) {
            body = body.child(
                div()
                    .flex()
                    .gap_3()
                    .child(meter("CPU", stats.cpu / 100., format!("{:.0}%", stats.cpu), &theme))
                    .child(meter("Memory", stats.mem_used_mb / stats.mem_total_mb.max(1.), format!("{:.1} of {:.0} GB", stats.mem_used_mb / 1024., stats.mem_total_mb / 1024.), &theme))
                    .child(meter("Disk", stats.disk_used_gb / stats.disk_total_gb.max(1.), format!("{:.0} of {:.0} GB", stats.disk_used_gb, stats.disk_total_gb), &theme)),
            );
        }
        let mut details: Vec<(&str, String)> = vec![("Created", crate::time::ago_phrase(&sandbox.created_at))];
        if let Some(started) = sandbox.started_at.as_deref().filter(|_| running) {
            details.push(("Started", crate::time::ago_phrase(started)));
        }
        if !sandbox.repos.is_empty() {
            details.push(("Repositories", sandbox.repos.join(", ")));
        }
        if !sandbox.template.is_empty() {
            details.push(("Template", sandbox.template.clone()));
        }
        if let Some(origin) = &sandbox.forked_from {
            details.push(("Forked from", if origin.deleted { format!("{} (deleted)", origin.name) } else { origin.name.clone() }));
        }
        if !sandbox.node_name.is_empty() && store.me.as_ref().is_some_and(|me| me.admin) {
            details.push(("Worker", sandbox.node_name.clone()));
        }
        let mut details_card = card(&theme).px_4().py_1();
        for (i, (label, value)) in details.into_iter().enumerate() {
            details_card = details_card.child(
                div()
                    .py_2()
                    .flex()
                    .gap_4()
                    .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                    .text_size(px(13.))
                    .child(div().w(px(120.)).flex_none().text_color(theme.muted).child(label))
                    .child(div().flex_1().min_w_0().truncate().text_color(theme.text).child(value)),
            );
        }
        body = body.child(div().flex().flex_col().gap_2p5().child(ui::group_title("Details", cx)).child(details_card));
        if sandbox.state == "stopped" && sandbox.error.is_empty() {
            let mut notes: Vec<(String, bool)> = Vec::new();
            if let Some(day) = sandbox.delete_at.as_deref().filter(|_| sandbox.delete_warning).and_then(crate::time::day_label) {
                notes.push((format!("Deleted on {day} unless started. This server deletes sandboxes that stay stopped too long; starting it resets the clock."), true));
            }
            if !sandbox.stop_reason.is_empty() {
                notes.push((format!("{}. Start it to pick up where it left off.", sandbox.stop_reason.trim_end_matches('.')), false));
            }
            for (note, warn) in notes {
                body = body.child(card(&theme).p_4().when(warn, |d| d.border_color(theme.warning.opacity(0.5))).text_size(px(12.5)).text_color(if warn { theme.warning } else { theme.muted }).child(note));
            }
        }
        if sandbox.worker_offline {
            body = body.child(card(&theme).p_4().border_color(theme.warning.opacity(0.5)).text_size(px(12.5)).text_color(theme.warning).child(offline_note(&sandbox, admin)));
        }
        if !sandbox.error.is_empty() {
            body = body.child(card(&theme).p_4().border_color(theme.danger.opacity(0.5)).text_size(px(12.5)).text_color(theme.danger).child(sandbox.error.clone()));
        }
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
        let mut ports: Vec<(u16, String, bool, bool)> = sandbox
            .ports()
            .iter()
            .map(|p| {
                let process = listening.iter().find(|l| l.port == p.port).map(|l| l.process.clone()).unwrap_or_default();
                (p.port, process, true, p.public)
            })
            .collect();
        for port in &listening {
            if !ports.iter().any(|(p, ..)| *p == port.port) {
                ports.push((port.port, port.process.clone(), false, false));
            }
        }
        if running || !ports.is_empty() {
            let mut list = card(&theme);
            if ports.is_empty() {
                list = list.child(div().p_4().text_size(px(12.5)).text_color(theme.faint).child("Nothing is listening on a port yet. Start a server in the sandbox and it shows up here."));
            }
            for (i, (port, process, configured, public)) in ports.into_iter().enumerate() {
                let (open_id, toggle_id, remove_id) = (f.clone(), f.clone(), f.clone());
                let access = if !configured {
                    "Not shared yet"
                } else if public {
                    "Public link, anyone can open it"
                } else {
                    "Private link, signed"
                };
                list = list.child(
                    div()
                        .px_4()
                        .py_2()
                        .flex()
                        .items_center()
                        .gap_3()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .child(ui::icon(if public { Icon::Globe } else { Icon::Lock }, 14., theme.faint))
                        .child(ui::mono(format!(":{port}")).text_color(theme.text))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .gap_1p5()
                                .text_size(px(12.5))
                                .text_color(theme.muted)
                                .when(!process.is_empty(), |d| d.child(process.clone()).child("·"))
                                .child(div().truncate().child(access)),
                        )
                        .child(
                            button(("port-access", i), if public { "Make private" } else { "Make public" })
                                .small()
                                .ghost()
                                .disabled(!running)
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    let id = toggle_id.clone();
                                    this.store.update(cx, |store, cx| store.set_port(id, port, !public, cx));
                                })),
                        )
                        .when(configured, |d| {
                            d.child(button(("port-remove", i), "Stop sharing").small().ghost().on_click(cx.listener(move |this, _, _, cx| {
                                let id = remove_id.clone();
                                this.store.update(cx, |store, cx| store.remove_port(id, port, cx));
                            })))
                        })
                        .child(button(("open-port", i), "Open").icon(Icon::External).small().disabled(!running).on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenPreview(open_id.clone(), port), window, cx)))),
                );
            }
            body = body.child(div().flex().flex_col().gap_2p5().child(ui::group_title("Previews", cx)).child(list));
        }
        body = body.child(self.sandbox_sessions(&sandbox, &sessions, running, cx));
        page("sandbox", &theme).child(body).into_any_element()
    }

    fn sandbox_sessions(&self, sandbox: &crate::api::Sandbox, sessions: &[Session], running: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let count = sessions.len();
        let show_all = self.sandbox_sessions_all.contains(&sandbox.id);
        let can_start = running && sandbox.access != "view";
        let header = div()
            .flex()
            .items_center()
            .gap_2()
            .child(ui::icon(Icon::Message, 14., theme.muted))
            .child(ui::group_title("Claude sessions", cx))
            .when(count > 0, |d| d.child(div().px_1p5().rounded(px(5.)).bg(theme.field).text_size(px(11.)).text_color(theme.muted).child(count.to_string())))
            .child(div().flex_1())
            .when(can_start, |d| {
                d.child(button("sb-sessions-new", "New session").icon(Icon::Plus).small().on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSession, window, cx))))
            });
        let content = if !running && sessions.is_empty() {
            card(&theme).p_5().text_size(px(13.)).text_color(theme.muted).child("Sessions are listed while the sandbox is running.").into_any_element()
        } else if sessions.is_empty() {
            card(&theme)
                .p_5()
                .text_size(px(13.))
                .line_height(px(19.))
                .text_color(theme.muted)
                .child(
                    div()
                        .flex()
                        .flex_wrap()
                        .items_baseline()
                        .gap_1()
                        .child("No Claude sessions yet. Start one here or with")
                        .child(ui::mono(format!("ent use {}", sandbox.name)).text_size(px(12.)).text_color(theme.text))
                        .child("and")
                        .child(ui::mono("ent claude").text_size(px(12.)).text_color(theme.text))
                        .child("."),
                )
                .into_any_element()
        } else {
            let shown = if show_all { count } else { count.min(SANDBOX_SESSIONS_SHOWN) };
            let mut list = card(&theme).p_1();
            for (i, session) in sessions.iter().take(shown).enumerate() {
                list = list.child(self.session_row(session, i, false, cx));
            }
            if count > SANDBOX_SESSIONS_SHOWN {
                let id = sandbox.id.clone();
                list = list.child(
                    div()
                        .id("sb-sessions-more")
                        .mx_1()
                        .mt_0p5()
                        .px_2()
                        .py_2()
                        .rounded(px(8.))
                        .border_t_1()
                        .border_color(theme.border)
                        .text_size(px(12.5))
                        .text_color(theme.muted)
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover).text_color(theme.text))
                        .child(if show_all { "Show fewer".to_string() } else { format!("Show all {count}") })
                        .on_click(cx.listener(move |this, _, _, cx| {
                            if !this.sandbox_sessions_all.remove(&id) {
                                this.sandbox_sessions_all.insert(id.clone());
                            }
                            cx.notify();
                        })),
                );
            }
            list.into_any_element()
        };
        div().flex().flex_col().gap_2p5().child(header).child(content).into_any_element()
    }

    fn routine_card(&self, routine: &Routine, index: usize, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let running = store.busy.contains(&routine.id) || routine.last_run.as_ref().is_some_and(|r| r.active());
        let status_color = match routine.status.as_str() {
            "active" => theme.success,
            "paused" => theme.warning,
            "suggested" => theme.link,
            _ => theme.faint,
        };
        let schedule = if !routine.describe.is_empty() {
            routine.describe.clone()
        } else {
            routine.triggers.iter().map(|t| if t.describe.is_empty() { t.kind.clone() } else { t.describe.clone() }).collect::<Vec<_>>().join(", ")
        };
        let next = routine.next_fire_at.as_deref().map(until).filter(|s| !s.is_empty());
        let last = routine.last_run.clone();
        let id = routine.id.clone();
        let session_route = last
            .as_ref()
            .and_then(|r| r.session.as_ref())
            .filter(|s| !s.claude_id.is_empty())
            .map(|s| Route::Session(s.sandbox_id.clone(), s.claude_id.clone()));
        div()
            .px_4()
            .py_3()
            .flex()
            .flex_col()
            .gap_1p5()
            .when(index > 0, |d| d.border_t_1().border_color(theme.border))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0().truncate().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(routine.display_name().to_string()))
                    .when(routine.status != "active", |d| {
                        d.child(ui::chip(capitalize(&routine.status.replace('_', " ")), status_color))
                    })
                    .when(!(routine.reminder && matches!(routine.status.as_str(), "done" | "expired")), |d| {
                        d.child(
                            button(("run-routine", index), if running { "Running…" } else { "Run now" }).icon(Icon::Play)
                                .small()
                                .disabled(running)
                                .on_click(cx.listener(move |this, _, window, cx| this.run(Command::RunRoutine(id.clone()), window, cx))),
                        )
                    }),
            )
            .child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_1p5()
                    .text_size(px(12.))
                    .text_color(theme.muted)
                    .when(!schedule.is_empty(), |d| d.child(schedule))
                    .when_some(next, |d, next| d.child("·").child(format!("next {next}")))
                    .when(!routine.place_name.is_empty(), |d| d.child("·").child(routine.place_name.clone())),
            )
            .when_some(last, |d, run| {
                let color = match run.status.as_str() {
                    "succeeded" | "done" | "delivered" | "passed" => theme.success,
                    "failed" | "error" | "timed_out" => theme.danger,
                    _ if run.active() => theme.link,
                    _ => theme.faint,
                };
                let when = run.finished_at.as_deref().or(run.started_at.as_deref()).unwrap_or(&run.created_at).to_string();
                let summary = if !run.summary.is_empty() { run.summary.clone() } else if !run.reason.is_empty() { run.reason.clone() } else { run.outcome.clone() };
                d.child(
                    div()
                        .id(("routine-run", index))
                        .flex()
                        .items_center()
                        .gap_2()
                        .text_size(px(12.))
                        .text_color(theme.faint)
                        .child(ui::dot(color))
                        .child(format!("Last run {} {}", run.status.replace('_', " "), ago(&when)))
                        .when(!summary.is_empty(), |d| d.child("·").child(div().min_w_0().truncate().text_color(theme.muted).child(summary.lines().next().unwrap_or_default().to_string())))
                        .when_some(session_route, |d, route| {
                            d.child(div().flex_1()).child(
                                button(("routine-session", index), "Open session").small().ghost().on_click(cx.listener(move |this, _, window, cx| this.navigate_public(route.clone(), window, cx))),
                            )
                        }),
                )
            })
            .into_any_element()
    }

    pub fn render_routines(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let loaded = store.routines_loaded || !store.routines.is_empty();
        let mut routines: Vec<Routine> = store.routines.iter().filter(|r| !r.reminder).cloned().collect();
        let mut reminders: Vec<Routine> = store.routines.iter().filter(|r| r.reminder).cloned().collect();
        routines.sort_by_key(|r| (r.status != "active", r.display_name().to_lowercase()));
        reminders.sort_by_key(|r| (r.status != "active", r.next_fire_at.clone().unwrap_or_else(|| "~".into())));
        let finished = reminders.iter().filter(|r| r.status != "active").count();
        if finished > 3 {
            let keep = reminders.len() - finished + 3;
            reminders.truncate(keep);
        }
        let mut body = column().child(
            div()
                .flex()
                .flex_col()
                .gap_1()
                .child(large_title("Routines", &theme))
                .child(div().text_size(px(13.)).text_color(theme.muted).child("Prompts that run on a schedule or a webhook, and reminders Claude set for later. Create and edit them from Claude or the web dashboard.")),
        );
        for (label, list) in [("Reminders", reminders), ("Routines", routines)] {
            if list.is_empty() && label == "Reminders" {
                continue;
            }
            let content = if list.is_empty() {
                card(&theme)
                    .p_5()
                    .text_size(px(13.))
                    .text_color(theme.faint)
                    .child(if loaded { "No routines yet. Ask Claude to do something every morning, or create one in the dashboard." } else { "Loading…" })
                    .into_any_element()
            } else {
                let mut c = card(&theme);
                for (i, routine) in list.iter().enumerate() {
                    c = c.child(self.routine_card(routine, i + if label == "Reminders" { 10000 } else { 0 }, cx));
                }
                c.into_any_element()
            };
            body = body.child(div().flex().flex_col().gap_2p5().child(ui::group_title(label, cx)).child(content));
        }
        page("routines", &theme).child(body)
    }
}

fn capitalize(value: &str) -> String {
    let mut chars = value.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().collect::<String>() + chars.as_str(),
        None => String::new(),
    }
}

fn meter(label: &'static str, fraction: f64, value: String, theme: &Theme) -> gpui::Div {
    let fraction = fraction.clamp(0., 1.) as f32;
    let color = if fraction > 0.9 { theme.danger } else if fraction > 0.75 { theme.warning } else { theme.text };
    div()
        .flex_1()
        .min_w_0()
        .rounded(px(10.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .px_3p5()
        .py_3()
        .flex()
        .flex_col()
        .gap_2()
        .child(
            div()
                .flex()
                .items_baseline()
                .gap_2()
                .child(div().flex_1().text_size(px(12.)).text_color(theme.muted).child(label))
                .child(div().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(value)),
        )
        .child(
            div()
                .h(px(4.))
                .w_full()
                .rounded_full()
                .bg(theme.field)
                .child(div().h_full().w(gpui::relative(fraction)).rounded_full().bg(color.opacity(0.85))),
        )
}

fn offline_note(sandbox: &crate::api::Sandbox, admin: bool) -> String {
    let host = if admin && !sandbox.node_name.is_empty() { sandbox.node_name.as_str() } else { "The machine this sandbox runs on" };
    if sandbox.running() {
        format!("{host} is offline, so this sandbox cannot be reached. It comes back when the machine reconnects.")
    } else {
        format!("{host} is offline and holds this sandbox's disk, so it cannot start, move or be copied until it reconnects.")
    }
}

#[cfg(test)]
mod offline_tests {
    use super::offline_note;
    use crate::api::Sandbox;

    #[test]
    fn names_the_worker_only_for_admins() {
        let sandbox = Sandbox { node_name: "gcp-n2".into(), state: "running".into(), worker_offline: true, ..Default::default() };
        assert!(offline_note(&sandbox, true).starts_with("gcp-n2 is offline"));
        let member = offline_note(&sandbox, false);
        assert!(!member.contains("gcp-n2"));
        assert!(member.starts_with("The machine this sandbox runs on is offline"));
    }
}
