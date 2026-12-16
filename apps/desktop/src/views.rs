use gpui::{AnyElement, Context, FontWeight, Window, div, prelude::*, px, relative};

use crate::api::Session;
use crate::store::sessions_of;
use crate::theme::{ActiveTheme, Theme};
use crate::palette::Command;
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

const SANDBOX_SESSIONS_SHOWN: usize = 8;

fn page(id: &'static str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div().id(id).size_full().overflow_y_scroll().bg(theme.page)
}

fn card(theme: &Theme) -> gpui::Div {
    ui::grouped(theme)
}

impl Workspace {
    fn session_row(&self, session: &Session, _index: usize, show_sandbox: bool, cx: &mut Context<Self>) -> AnyElement {
        self.session_list_row(session, &[], show_sandbox, "sandbox-page", cx)
    }

    pub fn render_new_session(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let composer = self.new_session.clone();
        let subtitle = "Claude Code in one of your sandboxes";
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
                .child(div().text_size(px(22.)).line_height(px(28.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("What should Claude work on?")),
        };
        div()
            .id("new-session")
            .size_full()
            .flex()
            .flex_col()
            .bg(theme.app)
            .child(header)
            .child(middle)
            .when_some(composer.filter(|_| self.starting.is_none()), |d, composer| d.child(div().flex_none().flex().justify_center().px_6().pb_4().child(div().w_full().max_w(px(760.)).child(composer))))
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
        let Some(sandbox) = store.any_sandbox(id).cloned() else {
            return page("sandbox-missing", &theme).child(ui::empty_state("Sandbox not found", "It may have been deleted.", None, cx)).into_any_element();
        };
        let sessions: Vec<Session> = sessions_of(&store.sessions, id).into_iter().cloned().collect();
        let logins: Vec<_> = store.logins.iter().filter(|l| l.sandbox_id == id).cloned().collect();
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
        body = body.child(self.sandbox_sessions(&sandbox, &sessions, running, cx));
        body = self.sandbox_overview_rest(body, &sandbox, cx);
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
}
