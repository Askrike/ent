use gpui::{AnyElement, ClipboardItem, Anchor, Context, FontWeight, SharedString, anchored, deferred, div, prelude::*, px};
use serde_json::json;

use super::kit;
use super::{SessionView, StreamState, session_status};
use crate::api::{self, Session, SessionShare};
use crate::models::{self, MODELS};
use crate::store::StoreEvent;
use crate::theme::{ActiveTheme, MONO_FONT, Theme};

const ARCHIVE_HINT: &str = "Stop Claude and hide this session from the list. Sending a message brings it back.";
const SHOWN_RELATIVES: usize = 4;

#[derive(Clone, Copy, PartialEq)]
pub enum Menu {
    Model,
    Subagent,
}

#[derive(Clone, PartialEq)]
pub enum Overlay {
    Share,
    Resume,
    ConfirmArchive,
    ConfirmDelete,
}

pub struct HeaderState {
    pub menu: Option<Menu>,
    pub overlay: Option<Overlay>,
    acting: Option<&'static str>,
    share: Option<SessionShare>,
    share_loading: bool,
    share_busy: Option<&'static str>,
    show_all_children: bool,
    chosen_model: Option<(String, String)>,
}

impl HeaderState {
    pub fn new() -> Self {
        Self { menu: None, overlay: None, acting: None, share: None, share_loading: false, share_busy: None, show_all_children: false, chosen_model: None }
    }
}

fn session_key_parent(session: &Session) -> Option<(String, String)> {
    (!session.parent_id.is_empty()).then(|| (if session.parent_sandbox_id.is_empty() { session.sandbox_id.clone() } else { session.parent_sandbox_id.clone() }, session.parent_id.clone()))
}

impl SessionView {
    fn sandbox_access(&self, cx: &gpui::App) -> (bool, bool, String) {
        let sandbox = self.store.as_ref().and_then(|s| s.read(cx).sandbox(&self.sandbox_id).cloned());
        let access = sandbox.as_ref().map(|s| s.access.clone()).unwrap_or_default();
        let can_use = access != "view";
        let owns = access.is_empty();
        (can_use, owns, sandbox.map(|s| s.name).unwrap_or_default())
    }

    fn act_session(&mut self, action: &'static str, cx: &mut Context<Self>) {
        if self.header.acting.is_some() {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        let (sandbox_id, session_id) = (self.sandbox_id.clone(), self.session_id.clone());
        if action == "archive" || action == "restore" {
            store.update(cx, |store, cx| store.archive_session(sandbox_id, session_id, action == "archive", cx));
            return;
        }
        self.header.acting = Some(action);
        cx.notify();
        let path = api::session_path(&sandbox_id, &session_id);
        let title = self.last_session.as_ref().map(|s| s.display_title().to_string()).unwrap_or_else(|| "The session".into());
        let task = store.update(cx, |store, cx| store.call(cx, move |c| c.delete(&path)));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            let deleted = this
                .update(cx, |this, cx| {
                    this.header.acting = None;
                    cx.notify();
                    let Some(store) = this.store.clone() else { return false };
                    match result {
                        Ok(()) => {
                            store.update(cx, |store, cx| {
                                store.sessions.retain(|s| !(s.sandbox_id == sandbox_id && s.id == session_id));
                                store.toast(format!("{title} was deleted"), None, false, cx);
                                store.refresh_sessions(&sandbox_id, cx);
                                cx.notify();
                            });
                            true
                        }
                        Err(error) => {
                            store.update(cx, |store, cx| store.fail("Could not delete the session", error, cx));
                            false
                        }
                    }
                })
                .unwrap_or(false);
            if deleted {
                cx.update(|cx| {
                    if let Some(window) = cx.active_window() {
                        window.update(cx, |_, window, cx| window.dispatch_action(Box::new(crate::workspace::GoHome), cx)).ok();
                    }
                });
            }
        })
        .detach();
    }

    fn ask_archive(&mut self, cx: &mut Context<Self>) {
        if self.last_session.as_ref().is_some_and(|s| s.running && s.attached) {
            self.header.overlay = Some(Overlay::ConfirmArchive);
            cx.notify();
            return;
        }
        self.act_session("archive", cx);
    }

    fn change_model(&mut self, model: String, cx: &mut Context<Self>) {
        self.header.menu = None;
        let Some(store) = self.store.clone() else { return };
        let path = format!("{}/model", api::session_path(&self.sandbox_id, &self.session_id));
        let label = models::label(&model);
        let from = self.last_session.as_ref().map(|s| s.model.clone()).unwrap_or_default();
        let chosen = model.clone();
        let task = store.update(cx, |store, cx| store.call(cx, move |c| c.post::<Option<serde_json::Value>>(&path, json!({ "model": model }))));
        cx.notify();
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                let Some(store) = this.store.clone() else { return };
                let sandbox_id = this.sandbox_id.clone();
                match result {
                    Ok(change) => {
                        let confirm = change.as_ref().and_then(|c| c.get("confirm")).and_then(|c| c.as_bool()) == Some(true);
                        if confirm {
                            store.update(cx, |store, cx| store.toast(format!("Confirm the switch to {label}"), Some("Claude asks below: the next reply re-reads the whole conversation, so it is slower and uses more tokens.".into()), false, cx));
                            this.list_state.set_follow_mode(gpui::FollowMode::Tail);
                        } else {
                            this.header.chosen_model = Some((chosen, from));
                            store.update(cx, |store, cx| store.toast(format!("Switching to {label}"), None, false, cx));
                        }
                        store.update(cx, |store, cx| store.refresh_sessions(&sandbox_id, cx));
                    }
                    Err(error) => store.update(cx, |store, cx| store.fail("Could not change the model", error, cx)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn change_subagent_model(&mut self, model: String, cx: &mut Context<Self>) {
        self.header.menu = None;
        let Some(store) = self.store.clone() else { return };
        let path = format!("{}/subagent-model", api::session_path(&self.sandbox_id, &self.session_id));
        let label = models::subagent_label(&model);
        let task = store.update(cx, |store, cx| store.call(cx, move |c| c.put::<Option<serde_json::Value>>(&path, json!({ "model": model }))));
        cx.notify();
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                let Some(store) = this.store.clone() else { return };
                let sandbox_id = this.sandbox_id.clone();
                match result {
                    Ok(_) => store.update(cx, |store, cx| {
                        store.toast(format!("Switched to {label}"), Some("New subagents use it from now on.".into()), false, cx);
                        store.refresh_sessions(&sandbox_id, cx);
                    }),
                    Err(error) => store.update(cx, |store, cx| store.fail("Could not change the subagent model", error, cx)),
                }
            })
            .ok();
        })
        .detach();
    }

    fn shown_model(&mut self) -> String {
        let current = self.last_session.as_ref().map(|s| s.model.clone()).unwrap_or_default();
        if let Some((chosen, from)) = &self.header.chosen_model {
            if *from == current {
                return chosen.clone();
            }
        }
        self.header.chosen_model = None;
        models::choice(&current)
    }

    fn open_share(&mut self, cx: &mut Context<Self>) {
        self.header.overlay = Some(Overlay::Share);
        self.header.share = None;
        self.header.share_loading = true;
        cx.notify();
        let Some(client) = self.client.clone() else { return };
        let path = format!("{}/share", api::session_path(&self.sandbox_id, &self.session_id));
        let task = cx.background_executor().spawn(async move { client.get::<Option<SessionShare>>(&path) });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.header.share_loading = false;
                match result {
                    Ok(share) => this.header.share = share,
                    Err(error) if error.status == 404 => this.header.share = None,
                    Err(error) => {
                        if let Some(store) = this.store.clone() {
                            store.update(cx, |store, cx| store.fail("Could not load sharing", error, cx));
                        }
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn set_share(&mut self, access: Option<&'static str>, cx: &mut Context<Self>) {
        if self.header.share_busy.is_some() {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        self.header.share_busy = Some(access.unwrap_or("stop"));
        cx.notify();
        let path = format!("{}/share", api::session_path(&self.sandbox_id, &self.session_id));
        let task = store.update(cx, |store, cx| {
            store.call(cx, move |c| match access {
                Some(access) => c.put::<Option<SessionShare>>(&path, json!({ "access": access })),
                None => c.delete(&path).map(|_| None),
            })
        });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.header.share_busy = None;
                let store = this.store.clone();
                match result {
                    Ok(share) => {
                        if access.is_none() {
                            if let Some(store) = store {
                                store.update(cx, |store, cx| store.toast("Link turned off", Some("Anyone who opens it now sees that it is no longer shared.".into()), false, cx));
                            }
                        }
                        this.header.share = share;
                    }
                    Err(error) => {
                        if let Some(store) = store {
                            let what = if access.is_some() { "Could not share the session" } else { "Could not stop sharing" };
                            store.update(cx, |store, cx| store.fail(what, error, cx));
                        }
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub(super) fn close_overlay(&mut self, cx: &mut Context<Self>) -> bool {
        if self.header.overlay.take().is_some() || self.header.menu.take().is_some() {
            cx.notify();
            return true;
        }
        false
    }

    pub(super) fn render_header(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let session = self.session(cx).cloned();
        let (can_use, owns, sandbox_name) = self.sandbox_access(cx);
        let title: SharedString = session.as_ref().map(|s| s.display_title().to_string()).unwrap_or_else(|| "Session".into()).into();
        let sandbox: SharedString = session.as_ref().map(|s| s.sandbox_name.clone()).filter(|n| !n.is_empty()).unwrap_or(if sandbox_name.is_empty() { self.sandbox_id.clone() } else { sandbox_name }).into();
        let asks = match (&self.store, &session) {
            (Some(store), Some(s)) => store.read(cx).session_needs_you(s),
            _ => false,
        };
        let (label, color) = session_status(session.as_ref(), asks, &theme);
        let working = session.as_ref().is_some_and(|s| s.working);
        let archived = session.as_ref().is_some_and(|s| s.archived);
        let acting = self.header.acting;
        let sandbox_id = self.sandbox_id.clone();
        let crumb = |id: &'static str, text: SharedString, theme: &Theme| {
            let (hover, color) = (theme.text, theme.faint);
            div().id(id).cursor_pointer().text_color(color).hover(move |s| s.text_color(hover)).child(text)
        };
        let toolbar = div()
            .id("session-toolbar")
            .flex_none()
            .h(px(crate::workspace::TOOLBAR_HEIGHT))
            .px_4()
            .flex()
            .items_center()
            .gap_1()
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
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1()
                            .text_size(px(11.5))
                            .child(crumb("crumb-sessions", "Sessions".into(), &theme).on_click(|_, window, cx| {
                                cx.stop_propagation();
                                window.dispatch_action(Box::new(crate::workspace::GoHome), cx)
                            }))
                            .child(kit::glyph("chevronRight", 11., theme.faint))
                            .child(crumb("crumb-sandbox", sandbox.clone(), &theme).on_click(cx.listener(move |this, _, _, cx| {
                                cx.stop_propagation();
                                if let Some(store) = this.store.clone() {
                                    let id = sandbox_id.clone();
                                    store.update(cx, |_, cx| cx.emit(StoreEvent::OpenSandbox(id)));
                                }
                            }))),
                    )
                    .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).truncate().child(title)),
            )
            .when(!label.is_empty(), |d| d.child(div().mr_2().child(crate::ui::chip(label, color))))
            .when(working && can_use, |d| {
                d.child(
                    kit::tool_button("interrupt", "stop", "Stop", &theme)
                        .tooltip(kit::tip(format!("Interrupt Claude ({})", crate::ui::shortcut_label("secondary-."))))
                        .on_click(cx.listener(|this, _, _, cx| this.stop(cx))),
                )
            })
            .when(can_use, |d| {
                d.child(
                    kit::tool_button("session-terminal", "terminal", "Terminal", &theme)
                        .tooltip(kit::tip(format!("Open a terminal in this sandbox ({})", crate::ui::shortcut_label("secondary-t"))))
                        .on_click(|_, window, cx| window.dispatch_action(Box::new(crate::workspace::OpenTerminal), cx)),
                )
            })
            .child(
                kit::tool_button("session-desktop", "monitor", "Desktop", &theme)
                    .tooltip(kit::tip("Open this sandbox's screen, where Claude's browser runs"))
                    .on_click(cx.listener(|this, _, _, cx| {
                        if let Some(store) = this.store.clone() {
                            let id = this.sandbox_id.clone();
                            store.update(cx, |_, cx| cx.emit(StoreEvent::ShowDesktop(id)));
                        }
                    })),
            )
            .when(can_use, |d| {
                d.child(
                    kit::tool_button("session-resume", "terminal", "Resume in terminal", &theme)
                        .tooltip(kit::tip("Open this session from your own terminal"))
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.header.overlay = Some(Overlay::Resume);
                            cx.notify();
                        })),
                )
            })
            .when(owns, |d| {
                d.child(kit::tool_button("session-share", "link", "Share", &theme).tooltip(kit::tip("Create a read-only link to this session")).on_click(cx.listener(|this, _, _, cx| this.open_share(cx))))
            })
            .when(archived && can_use, |d| {
                d.child(
                    kit::tool_button("session-restore", "archiveRestore", "", &theme)
                        .when(acting.is_some(), |d| d.opacity(0.5))
                        .tooltip(kit::tip("Restore this session to the list"))
                        .on_click(cx.listener(|this, _, _, cx| this.act_session("restore", cx))),
                )
            })
            .when(archived && owns, |d| {
                let danger = theme.danger;
                d.child(
                    kit::tinted_tool_button("session-delete", "trash", "", danger, &theme)
                        .when(acting.is_some(), |d| d.opacity(0.5))
                        .tooltip(kit::tip("Delete this session"))
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.header.overlay = Some(Overlay::ConfirmDelete);
                            cx.notify();
                        })),
                )
            })
            .when(!archived && can_use, |d| {
                d.child(
                    kit::tool_button("session-archive", "archive", "Archive", &theme)
                        .when(acting.is_some(), |d| d.opacity(0.5))
                        .tooltip(kit::tip(ARCHIVE_HINT))
                        .on_click(cx.listener(|this, _, _, cx| this.ask_archive(cx))),
                )
            });
        let meta = session.map(|s| self.render_meta(&s, &theme, cx));
        div().flex_none().flex().flex_col().border_b_1().border_color(theme.border).child(toolbar).children(meta).into_any_element()
    }

    fn render_meta(&mut self, session: &Session, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let sessions = self.store.as_ref().map(|s| s.read(cx).sessions.clone()).unwrap_or_default();
        let parent_key = session_key_parent(session);
        let parent = parent_key.as_ref().and_then(|(sb, id)| sessions.iter().find(|s| s.sandbox_id == *sb && s.id == *id).cloned());
        let mut children: Vec<Session> = sessions.iter().filter(|s| session_key_parent(s) == Some((session.sandbox_id.clone(), session.id.clone()))).cloned().collect();
        children.sort_by(|a, b| b.updated_at.cmp(&a.updated_at));
        let shown_model = self.shown_model();
        let menu = self.header.menu;
        let mut row = div().flex().flex_wrap().items_center().gap_x_3().gap_y_1().px_4().pb_2().text_size(px(12.)).text_color(theme.muted);
        if !session.cwd.is_empty() {
            let cwd = session.cwd.clone();
            row = row.child(
                div()
                    .id("meta-cwd")
                    .flex()
                    .items_center()
                    .gap_1()
                    .font_family(MONO_FONT)
                    .tooltip(kit::tip(cwd.clone()))
                    .child(kit::glyph("folder", 13., theme.faint))
                    .child(div().max_w(px(320.)).truncate().child(crate::ui::short_path(&cwd))),
            );
        }
        if session.running && !session.model.is_empty() {
            let label = if shown_model.is_empty() { session.model.clone() } else { models::label(&shown_model) };
            let options: Vec<(String, String)> = MODELS.iter().map(|m| (m.value.to_string(), m.label.to_string())).collect();
            row = row.child(self.dropdown("meta-model", None, label, session.model.clone(), menu == Some(Menu::Model), Menu::Model, options, shown_model.clone(), theme, cx, |this, value, cx| this.change_model(value, cx)));
        } else if !session.model.is_empty() {
            row = row.child(div().id("meta-model-label").tooltip(kit::tip(session.model.clone())).child(models::label(&session.model)));
        }
        if session.running || !session.subagent_model.is_empty() {
            let label = models::subagent_label(&session.subagent_model);
            let mut options = vec![(String::new(), models::SUBAGENTS_AS_USUAL.to_string())];
            options.extend(MODELS.iter().map(|m| (m.value.to_string(), models::subagent_label(m.value))));
            let tooltip = if session.subagent_model.is_empty() { "Subagents use the session's model".to_string() } else { format!("Subagents use {}", session.subagent_model) };
            let current = models::choice(&session.subagent_model);
            if session.running {
                row = row.child(self.dropdown("meta-subagent", Some("bot"), label, tooltip, menu == Some(Menu::Subagent), Menu::Subagent, options, current, theme, cx, |this, value, cx| this.change_subagent_model(value, cx)));
            } else {
                row = row.child(div().id("meta-subagent-label").flex().items_center().gap_1().tooltip(kit::tip(tooltip)).child(kit::glyph("bot", 13., theme.faint)).child(label));
            }
        }
        if session.origin.as_ref().is_some_and(|o| o.kind == "routine" && (!o.name.is_empty() || !o.id.is_empty())) {
            let origin = session.origin.clone().unwrap_or_default();
            let name = if origin.name.is_empty() { origin.id.clone() } else { origin.name.replace(['-', '_'], " ") };
            row = row.child(
                div()
                    .id("meta-routine")
                    .flex()
                    .items_center()
                    .gap_1()
                    .tooltip(kit::tip("This session was started by a routine"))
                    .cursor_pointer()
                    .child(kit::glyph("repeat", 12., theme.faint))
                    .child("Started by routine")
                    .child(div().font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(name))
                    .on_click(|_, window, cx| window.dispatch_action(Box::new(crate::workspace::GoRoutines), cx)),
            );
        }
        if let Some(origin) = session.origin.as_ref().filter(|o| o.kind == "slack") {
            let name = if origin.name.is_empty() { "Slack".to_string() } else { origin.name.clone() };
            let href = origin.id.split_once(':').and_then(|(team, rest)| {
                let channel = rest.split(':').next().unwrap_or_default();
                (!team.is_empty() && !channel.is_empty()).then(|| format!("https://slack.com/app_redirect?team={}&channel={}", api::escape(team), api::escape(channel)))
            });
            row = row.child(
                div()
                    .id("meta-slack")
                    .flex()
                    .items_center()
                    .gap_1()
                    .tooltip(kit::tip("This session was started from Slack. Replies in the Slack thread come here."))
                    .when(href.is_some(), |d| d.cursor_pointer())
                    .child(kit::glyph("slack", 12., theme.faint))
                    .child("From Slack")
                    .child(div().font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(name))
                    .when_some(href, |d, href| d.on_click(move |_, _, cx| cx.open_url(&href))),
            );
        }
        if session.archived {
            row = row.child(
                div()
                    .flex()
                    .items_center()
                    .gap_1()
                    .px_1p5()
                    .py_0p5()
                    .rounded(px(5.))
                    .bg(theme.field)
                    .text_size(px(11.5))
                    .child(kit::glyph("archive", 11., theme.muted))
                    .child("Archived"),
            );
        }
        if matches!(self.state, StreamState::Reconnecting(_)) && session.running {
            row = row.child(div().flex().items_center().gap_1().text_color(theme.warning).child(crate::ui::dot(theme.warning)).child("Reconnecting…"));
        }
        let mut relatives = div().flex().flex_col().gap_0p5().px_4().pb_1().text_size(px(12.)).text_color(theme.muted);
        let mut has_relatives = false;
        if !session.parent_id.is_empty() {
            has_relatives = true;
            let (psb, pid) = parent_key.clone().unwrap_or_default();
            let label = parent.as_ref().map(|p| p.display_title().to_string()).unwrap_or_else(|| format!("session {}", session.parent_id.chars().take(8).collect::<String>()));
            relatives = relatives.child(div().flex().items_center().gap_1().child("Started by").child(self.relative_link("relative-parent".into(), label, psb, pid, None, theme, cx)));
        }
        if !children.is_empty() {
            has_relatives = true;
            let count = children.len();
            let visible: Vec<Session> = if self.header.show_all_children { children.clone() } else { children.iter().take(SHOWN_RELATIVES).cloned().collect() };
            let hidden = count - visible.len();
            let mut line = div().flex().flex_wrap().items_center().gap_1p5().child(format!("Started {count} session{}", if count == 1 { "" } else { "s" }));
            for (i, child) in visible.into_iter().enumerate() {
                let state_color = if child.needs_you() { Some(theme.warning) } else if child.running && child.working { Some(theme.link) } else { None };
                line = line.child(self.relative_link(SharedString::from(format!("relative-child-{i}")), child.display_title().to_string(), child.sandbox_id.clone(), child.id.clone(), state_color, theme, cx));
            }
            if hidden > 0 {
                line = line.child(
                    div()
                        .id("relative-more")
                        .cursor_pointer()
                        .text_color(theme.link)
                        .child(format!("{hidden} more"))
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.header.show_all_children = true;
                            cx.notify();
                        })),
                );
            }
            relatives = relatives.child(line);
        }
        div().flex().flex_col().when(has_relatives, |d| d.child(relatives)).child(row).into_any_element()
    }

    fn relative_link(&self, id: SharedString, label: String, sandbox_id: String, session_id: String, state: Option<gpui::Hsla>, theme: &Theme, cx: &mut Context<Self>) -> gpui::Stateful<gpui::Div> {
        let hover = theme.text;
        div()
            .id(id)
            .flex()
            .items_center()
            .gap_1()
            .max_w(px(260.))
            .cursor_pointer()
            .text_color(theme.link)
            .hover(move |s| s.text_color(hover))
            .when_some(state, |d, color| d.child(crate::ui::dot(color)))
            .child(div().truncate().child(label))
            .on_click(cx.listener(move |this, _, _, cx| {
                if let Some(store) = this.store.clone() {
                    let (a, b) = (sandbox_id.clone(), session_id.clone());
                    store.update(cx, |_, cx| cx.emit(StoreEvent::OpenSession(a, b)));
                }
            }))
    }

    #[allow(clippy::too_many_arguments)]
    fn dropdown(
        &self,
        id: &'static str,
        icon: Option<&'static str>,
        label: String,
        tooltip: String,
        open: bool,
        which: Menu,
        options: Vec<(String, String)>,
        current: String,
        theme: &Theme,
        cx: &mut Context<Self>,
        pick: fn(&mut SessionView, String, &mut Context<SessionView>),
    ) -> AnyElement {
        let selected = theme.selected;
        let trigger = div()
            .id(id)
            .flex()
            .items_center()
            .gap_1()
            .h(px(22.))
            .px_1p5()
            .rounded(px(6.))
            .bg(theme.field)
            .cursor_pointer()
            .hover(move |s| s.bg(selected))
            .when(!open, |d| d.tooltip(kit::tip(tooltip)))
            .when_some(icon, |d, icon| d.child(kit::glyph(icon, 12., theme.faint)))
            .child(label)
            .child(kit::glyph("chevronDown", 11., theme.faint))
            .on_click(cx.listener(move |this, _, _, cx| {
                this.header.menu = if this.header.menu == Some(which) { None } else { Some(which) };
                cx.notify();
            }));
        let menu = open.then(|| {
            let hover = theme.hover;
            deferred(
                anchored().anchor(Anchor::TopLeft).snap_to_window_with_margin(px(8.)).child(
                    div()
                        .id(SharedString::from(format!("{id}-menu")))
                        .mt(px(26.))
                        .min_w(px(200.))
                        .py_1()
                        .rounded(px(8.))
                        .border_1()
                        .border_color(theme.border_strong)
                        .bg(theme.elevated)
                        .shadow_md()
                        .text_size(px(12.5))
                        .on_mouse_down_out(cx.listener(|this, _, _, cx| {
                            this.header.menu = None;
                            cx.notify();
                        }))
                        .children(options.into_iter().enumerate().map(|(i, (value, label))| {
                            let active = value == current;
                            div()
                                .id((id, i))
                                .flex()
                                .items_center()
                                .gap_2()
                                .px_2p5()
                                .py_1()
                                .cursor_pointer()
                                .text_color(theme.text)
                                .hover(move |s| s.bg(hover))
                                .child(div().w(px(14.)).when(active, |d| d.child(kit::glyph("check", 12., theme.link))))
                                .child(label)
                                .on_click(cx.listener(move |this, _, _, cx| pick(this, value.clone(), cx)))
                        })),
                ),
            )
            .with_priority(2)
        });
        div().flex().flex_col().child(trigger).children(menu).into_any_element()
    }

    pub(super) fn render_overlay(&mut self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let overlay = self.header.overlay.clone()?;
        let theme = *cx.theme();
        let panel = div()
            .id("session-dialog")
            .w(px(480.))
            .max_w_full()
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_lg()
            .p_5()
            .flex()
            .flex_col()
            .gap_3()
            .on_mouse_down(gpui::MouseButton::Left, |_, _, cx| cx.stop_propagation());
        let heading = |icon: &str, title: &str, description: &str, theme: &Theme| {
            div()
                .flex()
                .gap_3()
                .child(div().pt(px(2.)).child(kit::glyph(icon, 18., theme.muted)))
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .flex_col()
                        .gap_1()
                        .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title.to_string()))
                        .child(div().text_size(px(13.)).text_color(theme.muted).child(description.to_string())),
                )
        };
        let close = |theme: &Theme, cx: &mut Context<Self>| kit::pill_button("dialog-close", None, "Close", false, theme).on_click(cx.listener(|this, _, _, cx| {
            this.header.overlay = None;
            cx.notify();
        }));
        let body = match overlay {
            Overlay::Resume => {
                let sandbox = self.last_session.as_ref().map(|s| s.sandbox_name.clone()).filter(|n| !n.is_empty()).unwrap_or_else(|| self.sandbox_id.clone());
                let command = format!("ent sessions -s {sandbox} {}", self.session_id.chars().take(8).collect::<String>());
                let copied = command.clone();
                panel
                    .child(heading("terminal", "Resume in terminal", "Run this on your own computer to open the session in your terminal. If Claude is still running you join it live, otherwise it picks up where it left off.", &theme))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .rounded(px(8.))
                            .bg(theme.code_bg)
                            .px_3()
                            .py_2()
                            .font_family(MONO_FONT)
                            .text_size(px(12.5))
                            .text_color(theme.text)
                            .child(div().flex_1().min_w_0().child(command))
                            .child(kit::pill_button("resume-copy", Some("copy"), "Copy", false, &theme).on_click(move |_, _, cx| cx.write_to_clipboard(ClipboardItem::new_string(copied.clone())))),
                    )
                    .child(div().text_size(px(12.)).text_color(theme.faint).child("It runs in tmux inside the sandbox, so press ctrl-b d to detach and Claude keeps working. You need the ent CLI, signed in to this server."))
                    .child(div().flex().justify_end().child(close(&theme, cx)))
            }
            Overlay::ConfirmArchive | Overlay::ConfirmDelete => {
                let archive = overlay == Overlay::ConfirmArchive;
                let (title, text, label) = if archive {
                    ("Archive while it is open in a terminal?", "Someone has this session open in a terminal with ent claude. Archiving stops Claude there too; sending a message later brings it back.", "Archive")
                } else {
                    ("Delete this session?", "The session and its transcript are removed from the sandbox for good. This can't be undone.", "Delete session")
                };
                panel.child(heading(if archive { "archive" } else { "trash" }, title, text, &theme)).child(
                    div()
                        .flex()
                        .justify_end()
                        .gap_2()
                        .child(kit::pill_button("dialog-cancel", None, "Cancel", false, &theme).on_click(cx.listener(|this, _, _, cx| {
                            this.header.overlay = None;
                            cx.notify();
                        })))
                        .child(
                            kit::pill_button("dialog-confirm", Some(if archive { "archive" } else { "trash" }), label, true, &theme)
                                .when(!archive, |d| d.bg(theme.danger).border_color(theme.danger))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    this.header.overlay = None;
                                    this.act_session(if archive { "archive" } else { "delete" }, cx);
                                })),
                        ),
                )
            }
            Overlay::Share => {
                let mut panel = panel.child(heading("link", "Share session", "Give others a live, read-only view of this transcript. They can't send messages or change anything.", &theme));
                let busy = self.header.share_busy;
                let choices: [(&'static str, &str, &str, &str); 2] = [
                    ("members", "users", "Signed-in members", "Anyone who can sign in to this ent can read the session."),
                    ("public", "globe", "Anyone with the link", "No sign-in needed. Treat the link like a password."),
                ];
                if self.header.share_loading {
                    panel = panel.child(div().text_size(px(13.)).text_color(theme.faint).child("Loading…"));
                } else {
                    let share = self.header.share.clone();
                    if let Some(share) = &share {
                        let (url, open) = (share.url.clone(), share.url.clone());
                        panel = panel.child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .child(div().flex_1().min_w_0().truncate().rounded(px(8.)).border_1().border_color(theme.border_strong).bg(theme.app).px_3().py_1p5().font_family(MONO_FONT).text_size(px(12.5)).text_color(theme.text).child(share.url.clone()))
                                .child(kit::pill_button("share-copy", Some("copy"), "Copy link", false, &theme).on_click(cx.listener(move |this, _, _, cx| {
                                    cx.write_to_clipboard(ClipboardItem::new_string(url.clone()));
                                    if let Some(store) = this.store.clone() {
                                        store.update(cx, |store, cx| store.toast("Copied the link", None, false, cx));
                                    }
                                }))),
                        );
                        let _ = open;
                    }
                    let current = share.as_ref().map(|s| s.access.clone());
                    for (access, icon, label, detail) in choices {
                        let checked = current.as_deref() == Some(access);
                        let hover = theme.hover;
                        panel = panel.child(
                            div()
                                .id(SharedString::from(format!("share-{access}")))
                                .flex()
                                .items_center()
                                .gap_3()
                                .px_3()
                                .py_2()
                                .rounded(px(10.))
                                .border_1()
                                .border_color(if checked { theme.link } else { theme.border })
                                .when(checked, |d| d.bg(theme.accent_soft))
                                .when(busy.is_none(), |d| d.cursor_pointer().hover(move |s| s.bg(hover)))
                                .child(kit::glyph(icon, 16., theme.muted))
                                .child(
                                    div()
                                        .flex_1()
                                        .flex()
                                        .flex_col()
                                        .child(div().text_size(px(13.)).text_color(theme.text).child(label))
                                        .child(div().text_size(px(12.)).text_color(theme.muted).child(detail)),
                                )
                                .when(current.is_none(), |d| d.child(div().text_size(px(12.)).text_color(theme.link).child(if busy == Some(access) { "…" } else { "Create link" })))
                                .on_click(cx.listener(move |this, _, _, cx| this.set_share(Some(access), cx))),
                        );
                    }
                    if let Some(share) = share {
                        let url = share.url.clone();
                        panel = panel
                            .child(div().text_size(px(12.)).text_color(theme.faint).child("The transcript is read live from the sandbox, so viewers see new messages as they arrive and nothing while the sandbox is stopped."))
                            .child(
                                div()
                                    .flex()
                                    .items_center()
                                    .gap_2()
                                    .child(kit::pill_button("share-stop", Some("x"), "Stop sharing", false, &theme).text_color(theme.danger).on_click(cx.listener(|this, _, _, cx| this.set_share(None, cx))))
                                    .child(kit::pill_button("share-open", Some("external"), "Open", false, &theme).on_click(move |_, _, cx| cx.open_url(&url)))
                                    .child(div().flex_1())
                                    .child(close(&theme, cx)),
                            );
                    } else {
                        panel = panel.child(div().flex().justify_end().child(close(&theme, cx)));
                    }
                }
                panel
            }
        };
        Some(
            deferred(
                div()
                    .id("session-overlay")
                    .absolute()
                    .inset_0()
                    .bg(theme.overlay)
                    .flex()
                    .items_center()
                    .justify_center()
                    .p_6()
                    .on_mouse_down(gpui::MouseButton::Left, cx.listener(|this, _, _, cx| {
                        this.header.overlay = None;
                        cx.notify();
                    }))
                    .child(body),
            )
            .with_priority(3)
            .into_any_element(),
        )
    }
}
