use gpui::{AnyElement, Context, FontWeight, SharedString, Window, div, prelude::*, px};

use crate::api::{Routine, Session};
use crate::palette::Command;
use crate::store::sessions_of;
use crate::theme::{ActiveTheme, Theme};
use crate::time::{ago, until};
use crate::ui::{self, button};
use crate::workspace::{Route, Workspace};

fn page(id: &'static str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div().id(id).size_full().overflow_y_scroll().bg(theme.app)
}

fn column() -> gpui::Div {
    div().w_full().max_w(px(860.)).mx_auto().px_8().py_8().flex().flex_col().gap_6()
}

fn card(theme: &Theme) -> gpui::Div {
    div().w_full().rounded(px(10.)).border_1().border_color(theme.border).bg(theme.surface).flex().flex_col().overflow_hidden()
}

impl Workspace {
    fn session_row(&self, session: &Session, index: usize, show_sandbox: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let (label, color) = if session.needs_you() {
            ("Needs you", theme.warning)
        } else if session.working {
            ("Working", theme.accent)
        } else if session.running {
            ("Idle", theme.success)
        } else {
            ("Ended", theme.faint)
        };
        let route = Route::Session(session.sandbox_id.clone(), session.id.clone());
        let detail: SharedString = if !session.last_message.trim().is_empty() {
            session.last_message.lines().next().unwrap_or_default().to_string().into()
        } else {
            session.last_prompt.lines().next().unwrap_or_default().to_string().into()
        };
        div()
            .id(SharedString::from(format!("session-row-{index}-{}", session.id)))
            .px_4()
            .py_2p5()
            .flex()
            .items_center()
            .gap_3()
            .border_t_1()
            .border_color(if index == 0 { gpui::transparent_black() } else { theme.border })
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
                    .child(div().truncate().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(session.display_title().to_string()))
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
            .child(ui::chip(label, color))
            .into_any_element()
    }

    fn open_session_route(&mut self, route: Route, window: &mut Window, cx: &mut Context<Self>) {
        if let Route::Session(a, b) = route {
            self.open_session(a, b, window, cx);
        }
    }

    pub fn render_home(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let name = store.me.as_ref().map(|m| m.name.split_whitespace().next().unwrap_or(&m.login).to_string()).unwrap_or_default();
        let attention: Vec<Session> = store.needs_you().into_iter().cloned().collect();
        let mut recent: Vec<Session> = store.sessions.iter().filter(|s| !s.archived && !s.needs_you()).take(10).cloned().collect();
        recent.truncate(10);
        let logins = store.logins.clone();
        let running = store.sandboxes.iter().filter(|s| s.running()).count();
        let total = store.sandboxes.len();
        let loaded = store.loaded || store.has_cached_data();
        let working = store.sessions.iter().filter(|s| s.working).count();
        let mut body = column().child(
            div()
                .flex()
                .flex_col()
                .gap_1()
                .child(div().text_size(px(22.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(if name.is_empty() { "Welcome".to_string() } else { format!("Hi {name}") }))
                .child(div().text_size(px(13.)).text_color(theme.muted).child(format!(
                    "{running} of {total} sandboxes running · {working} session{} working",
                    if working == 1 { "" } else { "s" }
                ))),
        );
        if !attention.is_empty() || !logins.is_empty() {
            let mut list = card(&theme).border_color(theme.warning.opacity(0.4));
            for (i, session) in attention.iter().enumerate() {
                list = list.child(self.session_row(session, i, true, cx));
            }
            for (i, login) in logins.iter().enumerate() {
                let route = Route::Sandbox(login.sandbox_id.clone());
                list = list.child(
                    div()
                        .id(("login-row", i))
                        .px_4()
                        .py_2p5()
                        .flex()
                        .items_center()
                        .gap_3()
                        .border_t_1()
                        .border_color(theme.border)
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover))
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate_public(route.clone(), window, cx)))
                        .child(div().flex_1().text_size(px(13.5)).text_color(theme.text).child(format!("Claude asks you to sign in to {}", login.site)))
                        .child(ui::chip(login.sandbox_name.clone(), theme.warning)),
                );
            }
            body = body.child(div().flex().flex_col().gap_2().child(ui::section_label("Needs you", cx)).child(list));
        }
        body = body.child(
            div()
                .flex()
                .flex_col()
                .gap_2()
                .child(div().flex().items_center().child(ui::section_label("Recent sessions", cx)).child(div().flex_1()).child(
                    button("home-new-session", "New session").small().shortcut("secondary-n").on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSession, window, cx))),
                ))
                .child(if recent.is_empty() {
                    card(&theme)
                        .p_6()
                        .items_center()
                        .text_size(px(13.))
                        .text_color(theme.faint)
                        .child(if loaded { "No sessions yet. Start one with New session." } else { "Loading…" })
                        .into_any_element()
                } else {
                    let mut list = card(&theme);
                    for (i, session) in recent.iter().enumerate() {
                        list = list.child(self.session_row(session, i, true, cx));
                    }
                    list.into_any_element()
                }),
        );
        let shortcuts: [(&str, &str); 8] = [
            ("secondary-k", "Search sessions, sandboxes and commands"),
            ("secondary-n", "New Claude session"),
            ("secondary-j", "Jump to what needs you"),
            ("alt-up", "Previous / next session (Alt+↓)"),
            ("secondary-t", "Terminal for the current sandbox"),
            ("secondary-shift-o", "Open a preview link"),
            ("secondary-.", "Interrupt Claude"),
            ("secondary-shift-t", "Light or dark theme"),
        ];
        body = body.child(
            div().flex().flex_col().gap_2().child(ui::section_label("Keyboard", cx)).child(
                card(&theme).p_4().gap_2().children(shortcuts.into_iter().map(|(keys, label)| {
                    div().flex().items_center().gap_3().child(div().w(px(110.)).flex().child(ui::kbd(keys, cx))).child(div().text_size(px(12.5)).text_color(theme.muted).child(label))
                })),
            ),
        );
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

    pub fn render_sandbox(&mut self, id: &str, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let Some(sandbox) = store.sandbox(id).cloned() else {
            return page("sandbox-missing", &theme).child(ui::empty_state("Sandbox not found", "It may have been deleted.", None, cx)).into_any_element();
        };
        let sessions: Vec<Session> = sessions_of(&store.sessions, id).into_iter().cloned().collect();
        let listening = store.listening.get(id).cloned().unwrap_or_default();
        let logins: Vec<_> = store.logins.iter().filter(|l| l.sandbox_id == id).cloned().collect();
        let busy = sandbox.busy() || store.busy.contains(id);
        let running = sandbox.running();
        let color = ui::sandbox_state_color(&sandbox.state, cx);
        let sid = sandbox.id.clone();
        let info = format!(
            "{} · {} CPU · {} GB memory · {} GB disk{}",
            if sandbox.size.is_empty() { "custom" } else { &sandbox.size },
            sandbox.cpus,
            sandbox.memory_mb / 1024,
            sandbox.disk_gb,
            if sandbox.node_name.is_empty() { String::new() } else { format!(" · {}", sandbox.node_name) }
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
                            .child(div().flex().items_center().gap_2().child(div().text_size(px(22.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(sandbox.name.clone())).child(ui::chip(sandbox.state.clone(), color)))
                            .child(div().text_size(px(12.5)).text_color(theme.muted).child(info)),
                    ),
            )
            .child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_2()
                    .when(running, |el| {
                        el.child(button("sb-new-session", "New session").primary().shortcut("secondary-n").on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSession, window, cx))))
                            .child(button("sb-terminal", "Terminal").shortcut("secondary-t").on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenTerminal(a.clone()), window, cx))))
                            .child(button("sb-desktop", "Desktop").on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenDesktop(b.clone()), window, cx))))
                            .child(button("sb-stop", "Stop").disabled(busy).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StopSandbox(c.clone()), window, cx))))
                    })
                    .when(!running, |el| {
                        el.child(
                            button("sb-start", if busy { "Working…" } else { "Start" })
                                .primary()
                                .disabled(busy)
                                .on_click(cx.listener(move |this, _, window, cx| this.run(Command::StartSandbox(d.clone()), window, cx))),
                        )
                    })
                    .child(button("sb-rename", "Rename").ghost().on_click(cx.listener(move |this, _, window, cx| this.run(Command::RenameSandbox(e.clone()), window, cx)))),
            );
        if !sandbox.error.is_empty() {
            body = body.child(card(&theme).p_4().border_color(theme.danger.opacity(0.5)).text_size(px(12.5)).text_color(theme.danger).child(sandbox.error.clone()));
        }
        if !logins.is_empty() {
            let mut list = card(&theme).border_color(theme.warning.opacity(0.4));
            for (i, login) in logins.into_iter().enumerate() {
                let store_entity = self.store.clone();
                let desktop = store.desktop_url(&login.sandbox_name);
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
                            if action == "here" {
                                cx.open_url(&desktop);
                            }
                            store_entity.update(cx, |store, cx| store.answer_login(l1.clone(), action, cx));
                        }))
                        .child(button(("sb-login-decline", i), "Decline").ghost().small().on_click(move |_, _, cx| {
                            s2.update(cx, |store, cx| store.answer_login(l2.clone(), "decline", cx));
                        })),
                );
            }
            body = body.child(div().flex().flex_col().gap_2().child(ui::section_label("Sign-in requests", cx)).child(list));
        }
        let mut ports: Vec<(u16, String, bool)> = sandbox.ports().iter().map(|p| (p.port, if p.public { "Public link".to_string() } else { "Private link".to_string() }, true)).collect();
        for port in &listening {
            if !ports.iter().any(|(p, _, _)| *p == port.port) {
                ports.push((port.port, if port.process.is_empty() { "Listening".into() } else { port.process.clone() }, false));
            }
        }
        if running || !ports.is_empty() {
            let mut list = card(&theme);
            if ports.is_empty() {
                list = list.child(div().p_4().text_size(px(12.5)).text_color(theme.faint).child("Nothing is listening on a port yet. Start a server in the sandbox and it shows up here."));
            }
            for (i, (port, detail, shared)) in ports.into_iter().enumerate() {
                let sid = f.clone();
                list = list.child(
                    div()
                        .px_4()
                        .py_2()
                        .flex()
                        .items_center()
                        .gap_3()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .child(ui::mono(format!(":{port}")).text_color(theme.text))
                        .child(div().flex_1().text_size(px(12.5)).text_color(theme.muted).child(detail))
                        .when(shared, |d| d.child(ui::chip("shared", theme.accent)))
                        .child(button(("open-port", i), "Open").small().disabled(!running).on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenPreview(sid.clone(), port), window, cx)))),
                );
            }
            body = body.child(div().flex().flex_col().gap_2().child(ui::section_label("Previews", cx)).child(list));
        }
        body = body.child(
            div().flex().flex_col().gap_2().child(ui::section_label("Sessions", cx)).child(if sessions.is_empty() {
                card(&theme)
                    .p_5()
                    .text_size(px(13.))
                    .text_color(theme.faint)
                    .child(if running { "No Claude sessions in this sandbox yet." } else if busy { "Sessions show up once the sandbox is running." } else { "Start the sandbox to see its sessions." })
                    .into_any_element()
            } else {
                let mut list = card(&theme);
                for (i, session) in sessions.iter().enumerate() {
                    list = list.child(self.session_row(session, i, false, cx));
                }
                list.into_any_element()
            }),
        );
        page("sandbox", &theme).child(body).into_any_element()
    }

    fn routine_card(&self, routine: &Routine, index: usize, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let running = store.busy.contains(&routine.id) || routine.last_run.as_ref().is_some_and(|r| r.active());
        let status_color = match routine.status.as_str() {
            "active" => theme.success,
            "paused" => theme.warning,
            "suggested" => theme.accent,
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
                    .child(ui::chip(routine.status.clone(), status_color))
                    .when(!(routine.reminder && matches!(routine.status.as_str(), "done" | "expired")), |d| {
                        d.child(
                            button(("run-routine", index), if running { "Running…" } else { "Run now" })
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
                    _ if run.active() => theme.accent,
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
                .child(div().text_size(px(22.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Routines"))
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
            body = body.child(div().flex().flex_col().gap_2().child(ui::section_label(label, cx)).child(content));
        }
        page("routines", &theme).child(body)
    }
}
