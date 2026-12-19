use std::collections::HashSet;

use gpui::{
    AnyElement, App, Context, Entity, FocusHandle, Focusable, FontWeight, KeyDownEvent, SharedString, Subscription,
    WeakEntity, Window, div, prelude::*, px,
};
use serde::Deserialize;
use serde_json::json;

use crate::api;
use crate::input::{InputEvent, TextInput};
use crate::parts;
use crate::store::Store;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};
use crate::workspace::Workspace;

type Confirmed = Box<dyn FnOnce(&mut Workspace, &mut Window, &mut Context<Workspace>)>;

pub fn frame(title: impl Into<SharedString>, description: Option<SharedString>, width: f32, theme: &Theme) -> gpui::Div {
    div()
        .w(px(width))
        .max_h(px(720.))
        .rounded(px(14.))
        .border_1()
        .border_color(theme.border_strong)
        .bg(theme.elevated)
        .shadow_2xl()
        .p_5()
        .flex()
        .flex_col()
        .gap_4()
        .child(
            div()
                .flex()
                .flex_col()
                .gap_1()
                .child(div().text_size(px(15.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(title.into()))
                .when_some(description, |d, text| d.child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(text))),
        )
}

pub fn field(input: &Entity<TextInput>, focused: bool, multiline: bool, theme: &Theme) -> gpui::Div {
    div()
        .rounded(px(8.))
        .border_1()
        .border_color(if focused { theme.focus_ring } else { theme.border_strong })
        .bg(theme.app)
        .px_3()
        .py_2()
        .when(multiline, |d| d.min_h(px(64.)))
        .text_size(px(13.5))
        .line_height(px(20.))
        .text_color(theme.text)
        .child(input.clone())
}

fn footer(children: Vec<AnyElement>) -> gpui::Div {
    div().flex().items_center().gap_2().pt_1().child(div().flex_1()).children(children)
}

pub struct ConfirmModal {
    workspace: WeakEntity<Workspace>,
    title: SharedString,
    body: SharedString,
    label: SharedString,
    danger: bool,
    focus: FocusHandle,
    on_confirm: Option<Confirmed>,
}

impl ConfirmModal {
    fn confirm(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(done) = self.on_confirm.take() else { return };
        self.workspace
            .update(cx, |workspace, cx| {
                workspace.dismiss_modal(window, cx);
                done(workspace, window, cx);
            })
            .ok();
    }

    fn cancel(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.workspace.update(cx, |workspace, cx| workspace.dismiss_modal(window, cx)).ok();
    }
}

impl Focusable for ConfirmModal {
    fn focus_handle(&self, _: &App) -> FocusHandle {
        self.focus.clone()
    }
}

impl Render for ConfirmModal {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        frame(self.title.clone(), Some(self.body.clone()), 480., &theme)
            .track_focus(&self.focus)
            .on_key_down(cx.listener(|this, event: &KeyDownEvent, window, cx| match event.keystroke.key.as_str() {
                "enter" => this.confirm(window, cx),
                "escape" => this.cancel(window, cx),
                _ => {}
            }))
            .child(footer(vec![
                button("confirm-cancel", "Cancel").on_click(cx.listener(|this, _, window, cx| this.cancel(window, cx))).into_any_element(),
                button("confirm-ok", self.label.clone()).primary().danger(self.danger).on_click(cx.listener(|this, _, window, cx| this.confirm(window, cx))).into_any_element(),
            ]))
    }
}

impl Workspace {
    pub fn confirm(
        &mut self,
        title: impl Into<SharedString>,
        body: impl Into<SharedString>,
        label: impl Into<SharedString>,
        danger: bool,
        on_confirm: impl FnOnce(&mut Workspace, &mut Window, &mut Context<Workspace>) + 'static,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let workspace = cx.entity().downgrade();
        let (title, body, label) = (title.into(), body.into(), label.into());
        let modal = cx.new(|cx| ConfirmModal { workspace, title, body, label, danger, focus: cx.focus_handle(), on_confirm: Some(Box::new(on_confirm)) });
        let focus = modal.read(cx).focus.clone();
        self.open_modal_view(modal.into(), focus, window, cx);
    }

    pub fn open_share(&mut self, sandbox_id: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(sandbox) = self.store.read(cx).any_sandbox(&sandbox_id).cloned() else { return };
        let workspace = cx.entity().downgrade();
        let store = self.store.clone();
        let modal = cx.new(|cx| ShareModal::new(workspace, store, sandbox, cx));
        let focus = modal.read(cx).login.read(cx).focus_handle(cx);
        self.open_modal_view(modal.into(), focus, window, cx);
    }

    pub fn open_save_template(&mut self, sandbox_id: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(sandbox) = self.store.read(cx).any_sandbox(&sandbox_id).cloned() else { return };
        let workspace = cx.entity().downgrade();
        let store = self.store.clone();
        let modal = cx.new(|cx| SaveTemplateModal::new(workspace, store, sandbox, cx));
        let focus = modal.read(cx).name.read(cx).focus_handle(cx);
        self.open_modal_view(modal.into(), focus, window, cx);
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Member {
    pub user_id: String,
    pub login: String,
    pub name: String,
    pub role: String,
}

fn role_label(role: &str) -> &'static str {
    if role == "use" { "Can use" } else { "Can view" }
}

pub struct ShareModal {
    workspace: WeakEntity<Workspace>,
    store: Entity<Store>,
    sandbox: api::Sandbox,
    login: Entity<TextInput>,
    role: &'static str,
    members: Option<Vec<Member>>,
    members_unknown: bool,
    error: Option<String>,
    busy: HashSet<String>,
    pending: bool,
    _subscriptions: Vec<Subscription>,
}

impl ShareModal {
    fn new(workspace: WeakEntity<Workspace>, store: Entity<Store>, sandbox: api::Sandbox, cx: &mut Context<Self>) -> Self {
        let login = cx.new(|cx| TextInput::new(cx, "octocat"));
        let subscription = cx.subscribe(&login, |this: &mut Self, _, event: &InputEvent, cx| match event {
            InputEvent::Submit => this.share(cx),
            InputEvent::Cancel => this.close(cx),
            _ => cx.notify(),
        });
        let mut modal = Self { workspace, store, sandbox, login, role: "view", members: None, members_unknown: false, error: None, busy: HashSet::new(), pending: false, _subscriptions: vec![subscription] };
        modal.load(cx);
        modal
    }

    fn path(&self) -> String {
        format!("{}/members", api::sandbox_path(&self.sandbox.id))
    }

    fn load(&mut self, cx: &mut Context<Self>) {
        let path = self.path();
        let task = parts::request(&self.store, cx, move |c| c.get::<Option<Vec<Member>>>(&path));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                match result {
                    Ok(members) => {
                        this.members = Some(members.unwrap_or_default());
                        this.members_unknown = false;
                    }
                    Err(error) => {
                        this.members = Some(Vec::new());
                        this.members_unknown = true;
                        this.error = Some(api::failure_message("Could not load who can use this sandbox", &error));
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn put(&mut self, login: String, role: &'static str, done: impl FnOnce(&mut Self, &mut Context<Self>) + 'static, cx: &mut Context<Self>) {
        let path = self.path();
        let task = parts::request(&self.store, cx, move |c| c.send::<Option<Vec<Member>>>(ureq::http::Method::PUT, &path, Some(json!({ "login": login, "role": role }))));
        self.error = None;
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                match result {
                    Ok(members) => {
                        this.members = Some(members.unwrap_or_default());
                        this.members_unknown = false;
                        done(this, cx);
                    }
                    Err(error) => this.error = Some(api::failure_message("Could not share the sandbox", &error)),
                }
                this.pending = false;
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn share(&mut self, cx: &mut Context<Self>) {
        let login = self.login.read(cx).text().trim().to_string();
        if login.is_empty() || self.pending {
            return;
        }
        self.pending = true;
        let role = self.role;
        let name = self.sandbox.name.clone();
        let shared = login.clone();
        self.put(
            login,
            role,
            move |this, cx| {
                this.login.update(cx, |input, cx| input.set_text("", cx));
                this.role = "view";
                this.store.update(cx, |store, cx| store.toast(format!("Shared {name} with {shared}"), None, false, cx));
            },
            cx,
        );
        cx.notify();
    }

    fn change_role(&mut self, member: Member, role: &'static str, cx: &mut Context<Self>) {
        if member.role == role {
            return;
        }
        self.busy.insert(member.user_id.clone());
        let name = self.sandbox.name.clone();
        let id = member.user_id.clone();
        let login = member.login.clone();
        self.put(
            member.login,
            role,
            move |this, cx| {
                this.busy.remove(&id);
                this.store.update(cx, |store, cx| store.toast(format!("{login} {} {name}", role_label(role).to_lowercase()), None, false, cx));
            },
            cx,
        );
        cx.notify();
    }

    fn remove(&mut self, member: Member, cx: &mut Context<Self>) {
        self.busy.insert(member.user_id.clone());
        self.error = None;
        let path = format!("{}/{}", self.path(), api::escape(&member.user_id));
        let task = parts::request(&self.store, cx, move |c| c.delete(&path));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.busy.remove(&member.user_id);
                match result {
                    Ok(()) => {
                        if let Some(members) = &mut this.members {
                            members.retain(|m| m.user_id != member.user_id);
                        }
                        let login = member.login.clone();
                        this.store.update(cx, |store, cx| store.toast(format!("{login} no longer has access"), None, false, cx));
                    }
                    Err(error) => this.error = Some(api::failure_message("Could not remove access", &error)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn close(&mut self, cx: &mut Context<Self>) {
        let workspace = self.workspace.clone();
        cx.defer(move |cx| {
            if let Some(window) = cx.active_window().or_else(|| cx.windows().first().copied()) {
                window.update(cx, |_, window, cx| workspace.update(cx, |workspace, cx| workspace.dismiss_modal(window, cx)).ok()).ok();
            }
        });
    }
}

fn role_picker(id: &'static str, selected: &str, disabled: bool, theme: &Theme, on_pick: impl Fn(&'static str, &mut Window, &mut App) + Clone + 'static) -> gpui::Div {
    let picked = if selected == "use" { "use" } else { "view" };
    parts::segmented(id, &[("view", "Can view"), ("use", "Can use")], picked, theme, move |role, window, cx| {
        if !disabled {
            on_pick(role, window, cx)
        }
    })
}

impl Render for ShareModal {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let owner = if self.sandbox.owner.is_empty() { "its owner".to_string() } else { self.sandbox.owner.clone() };
        let focused = self.login.read(cx).focus_handle(cx).is_focused(window);
        let entity = cx.entity().downgrade();
        let description = if self.role == "use" {
            "Also uses the terminal and the desktop, runs commands, opens ports, starts, stops and restarts the sandbox, and starts and messages Claude sessions, which run on your Claude subscription."
        } else {
            "Watches the desktop and Claude sessions as they happen. Cannot type, click, open the terminal or run anything."
        };
        let warning = if self.role == "use" {
            "Can use means they can read your secrets. A terminal in this sandbox reaches everything in it: your Settings → Environment values, your GitHub access, your Claude sign-in and every file on its disk. Only give it to people you would hand those to. Nobody you share with can delete, rename, fork, move or share this sandbox, change its settings, or use your saved logins."
        } else {
            "Viewers see whatever is on the screen and in sessions, so close anything secret before they watch. Nobody you share with can delete, rename, fork, move or share this sandbox, change its settings, or use your saved logins."
        };
        let mut people = div().flex().flex_col().gap_2().child(div().text_size(px(11.5)).font_weight(FontWeight::MEDIUM).text_color(theme.faint).child("People with access"));
        match &self.members {
            None => people = people.child(parts::hint("Loading…", &theme)),
            Some(members) if members.is_empty() && self.members_unknown => {}
            Some(members) if members.is_empty() => {
                people = people.child(parts::hint(format!("Not shared with anyone yet: only {owner} and the server's admins can open it."), &theme));
            }
            Some(members) => {
                let mut list = ui::grouped(&theme);
                for (i, member) in members.iter().enumerate() {
                    let busy = self.busy.contains(&member.user_id);
                    let (pick_entity, remove_entity) = (entity.clone(), entity.clone());
                    let (pick_member, remove_member) = (member.clone(), member.clone());
                    list = list.child(
                        div()
                            .px_3()
                            .py_2()
                            .flex()
                            .items_center()
                            .gap_3()
                            .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                            .child(ui::icon(Icon::User, 15., theme.muted))
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .flex()
                                    .flex_col()
                                    .child(div().truncate().text_size(px(13.)).text_color(theme.text).child(member.login.clone()))
                                    .when(!member.name.is_empty(), |d| d.child(div().truncate().text_size(px(12.)).text_color(theme.faint).child(member.name.clone()))),
                            )
                            .child(role_picker("member-role", &member.role, busy, &theme, move |role, _, cx| {
                                let member = pick_member.clone();
                                pick_entity.update(cx, |this, cx| this.change_role(member, role, cx)).ok();
                            }))
                            .child(button(("member-remove", i), "Remove").small().ghost().disabled(busy).on_click(move |_, _, cx| {
                                let member = remove_member.clone();
                                remove_entity.update(cx, |this, cx| this.remove(member, cx)).ok();
                            })),
                    );
                }
                people = people.child(list);
            }
        }
        let pick_entity = entity.clone();
        frame(format!("Share {}", self.sandbox.name), Some("People you add open it from their own Sandboxes page. They need an account on this ent server already.".into()), 600., &theme)
            .child(
                div()
                    .flex()
                    .items_end()
                    .gap_2()
                    .child(div().flex_1().flex().flex_col().gap_1p5().child(parts::label("GitHub login", &theme)).child(field(&self.login, focused, false, &theme)))
                    .child(div().flex().flex_col().gap_1p5().child(parts::label("Access", &theme)).child(div().h(px(38.)).flex().items_center().child(role_picker("share-role", self.role, false, &theme, move |role, _, cx| {
                        pick_entity
                            .update(cx, |this, cx| {
                                this.role = role;
                                cx.notify();
                            })
                            .ok();
                    }))))
                    .child(div().h(px(38.)).flex().items_center().child(button("share-submit", "Share").icon(Icon::Plus).primary().disabled(self.pending).on_click(cx.listener(|this, _, _, cx| this.share(cx))))),
            )
            .child(parts::hint(description, &theme))
            .child(parts::callout(if self.role == "use" { Icon::Alert } else { Icon::Lock }, warning, if self.role == "use" { theme.warning } else { theme.muted }, &theme))
            .when_some(self.error.clone(), |d, error| d.child(div().text_size(px(12.5)).text_color(theme.danger).child(error)))
            .child(people)
            .child(footer(vec![button("share-done", "Done").on_click(cx.listener(|this, _, _, cx| this.close(cx))).into_any_element()]))
    }
}

pub struct SaveTemplateModal {
    workspace: WeakEntity<Workspace>,
    store: Entity<Store>,
    sandbox: api::Sandbox,
    name: Entity<TextInput>,
    setup: Entity<TextInput>,
    setup_edited: bool,
    templates: Vec<api::Template>,
    _subscriptions: Vec<Subscription>,
}

impl SaveTemplateModal {
    fn new(workspace: WeakEntity<Workspace>, store: Entity<Store>, sandbox: api::Sandbox, cx: &mut Context<Self>) -> Self {
        let initial = if sandbox.template.is_empty() { sandbox.name.clone() } else { sandbox.template.clone() };
        let name = cx.new(|cx| {
            let mut input = TextInput::new(cx, "");
            input.set_text(initial, cx);
            input.select_all_text(cx);
            input
        });
        let setup = cx.new(|cx| TextInput::new(cx, "cd ~/app && git pull && npm ci").multiline(6));
        let subscriptions = vec![
            cx.subscribe(&name, |this: &mut Self, _, event: &InputEvent, cx| match event {
                InputEvent::Submit => this.submit(cx),
                InputEvent::Cancel => this.close(cx),
                InputEvent::Changed => {
                    if this.name.read(cx).text().chars().any(|c| c.is_uppercase()) {
                        this.name.update(cx, |input, cx| input.lowercase_in_place(cx));
                    }
                    this.prefill(cx);
                    cx.notify();
                }
                _ => {}
            }),
            cx.subscribe(&setup, |this: &mut Self, _, event: &InputEvent, cx| match event {
                InputEvent::Submit => this.submit(cx),
                InputEvent::Cancel => this.close(cx),
                InputEvent::Changed => {
                    this.setup_edited = true;
                    cx.notify();
                }
                _ => {}
            }),
        ];
        let task = parts::request(&store, cx, |c| c.get::<Option<Vec<api::Template>>>("/api/v1/templates"));
        cx.spawn(async move |this, cx| {
            if let Ok(templates) = task.await {
                this.update(cx, |this, cx| {
                    this.templates = templates.unwrap_or_default();
                    this.prefill(cx);
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
        Self { workspace, store, sandbox, name, setup, setup_edited: false, templates: Vec::new(), _subscriptions: subscriptions }
    }

    fn existing(&self, cx: &App) -> Option<api::Template> {
        let name = self.name.read(cx).text().trim().to_string();
        self.templates.iter().find(|t| t.name == name).cloned()
    }

    fn prefill(&mut self, cx: &mut Context<Self>) {
        if self.setup_edited {
            return;
        }
        let setup = self.existing(cx).map(|t| t.setup).unwrap_or_default();
        if setup != self.setup.read(cx).text() {
            self.setup.update(cx, |input, cx| input.set_text(setup, cx));
            self.setup_edited = false;
        }
    }

    fn submit(&mut self, cx: &mut Context<Self>) {
        let name = self.name.read(cx).text().trim().to_string();
        if name.is_empty() {
            return;
        }
        let setup = self.setup.read(cx).text().to_string();
        let (id, sandbox_name) = (self.sandbox.id.clone(), self.sandbox.name.clone());
        self.store.update(cx, |store, cx| store.save_template(id, sandbox_name, name, setup, cx));
        self.close(cx);
    }

    fn close(&mut self, cx: &mut Context<Self>) {
        let workspace = self.workspace.clone();
        cx.defer(move |cx| {
            if let Some(window) = cx.active_window().or_else(|| cx.windows().first().copied()) {
                window.update(cx, |_, window, cx| workspace.update(cx, |workspace, cx| workspace.dismiss_modal(window, cx)).ok()).ok();
            }
        });
    }
}

fn cli_quote(value: &str) -> String {
    if !value.is_empty() && value.chars().all(|c| c.is_ascii_alphanumeric() || "_-./=:@".contains(c)) {
        value.to_string()
    } else {
        format!("'{}'", value.replace('\'', "'\\''"))
    }
}

pub fn save_template_command(sandbox: &str, name: &str, setup: &str) -> String {
    let name = if name.trim().is_empty() { sandbox } else { name.trim() };
    let mut parts = vec!["ent template save".to_string(), cli_quote(sandbox), cli_quote(name)];
    if !setup.trim().is_empty() {
        parts.push(format!("--setup {}", cli_quote(setup.trim())));
    }
    parts.join(" ")
}

impl Render for SaveTemplateModal {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let current = self.existing(cx).filter(|t| t.version > 0);
        let name_focused = self.name.read(cx).focus_handle(cx).is_focused(window);
        let setup_focused = self.setup.read(cx).focus_handle(cx).is_focused(window);
        let name_hint = match &current {
            Some(t) => format!("{} exists at v{}. Saving makes v{}; sandboxes made from older versions are unaffected.", t.name, t.version, t.version + 1),
            None => "Saving under an existing template name creates a new version. Sandboxes made from older versions are unaffected.".into(),
        };
        let action: SharedString = match &current {
            Some(t) => format!("Save as v{}", t.version + 1).into(),
            None => "Save template".into(),
        };
        let note = if self.sandbox.running() {
            format!("{} is paused for a moment while its disk is copied, then keeps running.", self.sandbox.name)
        } else {
            "The disk is copied in the background; the template is ready when the copy finishes.".into()
        };
        let command = save_template_command(&self.sandbox.name, self.name.read(cx).text(), self.setup.read(cx).text());
        let empty = self.name.read(cx).text().trim().is_empty();
        frame(
            format!("Save {} as a template", self.sandbox.name),
            Some("New sandboxes and routine runs can start from a frozen copy of this disk, with your repositories, packages and logins already in place.".into()),
            600.,
            &theme,
        )
        .child(div().flex().flex_col().gap_1p5().child(parts::label("Template name", &theme)).child(field(&self.name, name_focused, false, &theme)).child(parts::hint(name_hint, &theme)))
        .child(
            div()
                .flex()
                .flex_col()
                .gap_1p5()
                .child(div().flex().gap_1().child(parts::label("Setup command", &theme)).child(div().text_size(px(12.)).text_color(theme.faint).child("(optional)")))
                .child(field(&self.setup, setup_focused, true, &theme).font_family(crate::theme::MONO_FONT).text_size(px(12.5)))
                .child(parts::hint("Runs once as user user after each new sandbox\u{2019}s first boot, to bring the copy up to date.", &theme)),
        )
        .child(parts::callout(Icon::Help, note, theme.muted, &theme))
        .child(div().flex().flex_col().gap_1p5().child(div().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.faint).child("Or from your terminal")).child(parts::code_block("template-command", command, false, &theme)))
        .child(footer(vec![
            button("template-cancel", "Cancel").ghost().on_click(cx.listener(|this, _, _, cx| this.close(cx))).into_any_element(),
            button("template-save", action).icon(Icon::Template).primary().disabled(empty).on_click(cx.listener(|this, _, _, cx| this.submit(cx))).into_any_element(),
        ]))
    }
}
