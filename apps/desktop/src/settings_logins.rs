use std::collections::{HashMap, HashSet};

use std::cell::Cell;
use std::rc::Rc;

use gpui::{AnyElement, Bounds, Context, Entity, Focusable, FontWeight, KeyDownEvent, MouseButton, Pixels, ScrollHandle, SharedString, Window, canvas, div, point, prelude::*, px};
use serde_json::{Map, Value, json};
use ureq::http::Method;

use crate::api;
use crate::input::{InputEvent, TextInput};
use crate::settings_page::{Confirm, Pick, SettingsPage, api_error, call, fetch, overlay, table_head};
use crate::settings_types::*;
use crate::settings_ui::{self as sui, Glyph, Tone, badge, btn, glyph, hint};
use crate::theme::{ActiveTheme, Theme};

pub const TOTP_HINT: &str = "The setup key behind the QR code. ent makes the six-digit codes, so Claude can sign in again later.";

pub struct Provider {
    pub host: &'static str,
    pub name: &'static str,
    pub example: &'static str,
}

pub const PROVIDERS: [Provider; 4] = [
    Provider { host: "google.com", name: "Google", example: "you@gmail.com" },
    Provider { host: "github.com", name: "GitHub", example: "your GitHub user name" },
    Provider { host: "microsoft.com", name: "Microsoft", example: "you@outlook.com" },
    Provider { host: "apple.com", name: "Apple", example: "you@icloud.com" },
];

pub fn provider(host: &str) -> Option<&'static Provider> {
    PROVIDERS.iter().find(|p| p.host == host && !host.is_empty())
}

pub fn default_fields() -> Vec<LoginField> {
    vec![LoginField::new("username", "Username or email", "text", false), LoginField::new("password", "Password", "secret", false), LoginField::new("totp", "2FA secret", "totp", true)]
}

pub fn saved_fields(login: &SavedLogin) -> Vec<LoginField> {
    if login.fields.is_empty() { default_fields() } else { login.fields.clone() }
}

pub fn filled_fields(login: &SavedLogin) -> Vec<LoginField> {
    let fields = saved_fields(login);
    match &login.filled {
        None => fields.into_iter().filter(|f| f.kind != "totp" || login.has_totp).collect(),
        Some(filled) => fields.into_iter().filter(|f| filled.contains(&f.name)).collect(),
    }
}

pub fn display_field(fields: &[LoginField]) -> Option<LoginField> {
    fields.iter().find(|f| f.name == "username").or_else(|| fields.iter().find(|f| f.kind == "text")).cloned()
}

pub fn login_account(login: &SavedLogin) -> String {
    if !login.username.is_empty() {
        return login.username.clone();
    }
    filled_fields(login).into_iter().filter(|f| f.kind != "totp").map(|f| f.label).collect::<Vec<_>>().join(" · ")
}

fn join_and(labels: &[String]) -> String {
    match labels.len() {
        0 => "values".into(),
        1 => labels[0].clone(),
        n => format!("{} and {}", labels[..n - 1].join(", "), labels[n - 1]),
    }
}

pub fn forgets_text(login: &SavedLogin) -> String {
    if !login.via.is_empty() {
        return format!("ent forgets that this site signs in with {}.", provider(&login.via).map(|p| p.name).unwrap_or(&login.via));
    }
    let labels: Vec<String> = filled_fields(login).into_iter().map(|f| f.label.to_lowercase()).collect();
    format!("ent forgets the {} of this login.", join_and(&labels))
}

pub fn site_name(site: &str) -> String {
    let host = site.strip_prefix("https://").or_else(|| site.strip_prefix("http://")).unwrap_or(site);
    let host = host.strip_prefix("www.").unwrap_or(host);
    let host = host.split('/').next().unwrap_or_default();
    if host.is_empty() { site.to_string() } else { host.to_string() }
}

pub fn site_initial(site: &str) -> String {
    let host = site.split("://").last().unwrap_or(site);
    let host = host.strip_prefix("www.").unwrap_or(host);
    host.chars().find(|c| c.is_ascii_alphanumeric()).map(|c| c.to_ascii_uppercase().to_string()).unwrap_or_else(|| "?".into())
}

pub fn login_host(site: &str) -> String {
    let lower = site.trim().to_lowercase();
    let rest = match lower.find("://") {
        Some(at) if lower[..at].chars().all(|c| c.is_ascii_alphabetic()) => lower[at + 3..].to_string(),
        _ => lower,
    };
    let host = rest.split(['/', '?', '#']).next().unwrap_or_default();
    let host = host.rsplit('@').next().unwrap_or_default();
    let host = host.strip_prefix("www.").unwrap_or(host);
    host.split(':').next().unwrap_or_default().trim_end_matches('.').to_string()
}

pub fn parse_sites(raw: &str) -> Vec<String> {
    let mut hosts: Vec<String> = Vec::new();
    for part in raw.split(|c: char| c.is_whitespace() || c == ',') {
        let host = login_host(part);
        if !host.is_empty() && !hosts.contains(&host) {
            hosts.push(host);
        }
    }
    hosts
}

pub fn field_name(label: &str) -> String {
    let lower = label.trim().to_lowercase();
    let name = lower.split(|c: char| !c.is_ascii_alphanumeric()).filter(|s| !s.is_empty()).collect::<Vec<_>>().join("_");
    name.chars().take(40).collect()
}

pub fn matches_search(login: &SavedLogin, query: &str, sandbox_name: impl Fn(&str) -> String) -> bool {
    let words: Vec<String> = query.to_lowercase().split_whitespace().map(str::to_string).collect();
    if words.is_empty() {
        return true;
    }
    let mut parts = vec![login.site.clone()];
    parts.extend(login.other_sites.iter().cloned());
    parts.push(login.username.clone());
    parts.push(login.label.clone());
    parts.push(login_account(login));
    parts.push(login.via.clone());
    parts.push(provider(&login.via).map(|p| p.name.to_string()).unwrap_or_default());
    parts.push(if login.has_totp { "2fa".into() } else { String::new() });
    parts.push(if login.created_by.is_some() { "claude".into() } else { String::new() });
    parts.extend(login.sandboxes.iter().map(|id| sandbox_name(id)));
    let haystack = parts.join("\n").to_lowercase();
    words.iter().all(|w| haystack.contains(w.as_str()))
}

#[derive(Clone)]
pub enum Editing {
    Add,
    Edit(SavedLogin),
    Grant(SavedLogin),
}

pub struct Editor {
    pub editing: Editing,
    pub via: String,
    pub draft: Vec<LoginField>,
    pub fields: HashMap<String, Entity<TextInput>>,
    pub site: Entity<TextInput>,
    pub other_sites: Entity<TextInput>,
    pub account: Entity<TextInput>,
    pub compose: Entity<TextInput>,
    pub composing: bool,
    pub compose_hidden: bool,
    pub opened: HashSet<String>,
    pub removed: HashSet<String>,
    pub picks: HashSet<String>,
    pub saving: bool,
    pub error: Option<String>,
}

#[derive(Default)]
pub struct LoginsState {
    pub logins: Vec<SavedLogin>,
    pub loaded: bool,
    pub sandboxes: Vec<MySandbox>,
    pub editor: Option<Editor>,
    pub grant: String,
    pub scroll: ScrollHandle,
    /// A login just added, whose row scrolls into view once it is drawn.
    pub reveal: Option<String>,
}

fn sort_logins(logins: &mut [SavedLogin]) {
    logins.sort_by(|a, b| a.site.cmp(&b.site).then_with(|| a.username.cmp(&b.username)));
}

impl SettingsPage {
    pub fn load_logins(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("logins"),
            window,
            cx,
            |c| {
                let logins = fetch::<Vec<SavedLogin>>(c, "/api/v1/logins")?;
                let sandboxes = fetch::<Vec<MySandbox>>(c, "/api/v1/sandboxes?scope=mine").unwrap_or_default();
                let me = fetch::<MyUser>(c, "/api/v1/me").ok();
                Ok((logins, sandboxes, me))
            },
            |this, (mut logins, sandboxes, me), _, _| {
                sort_logins(&mut logins);
                let user = me.as_ref().map(|m| m.id.clone()).unwrap_or_default();
                let mut own: Vec<MySandbox> = sandboxes.into_iter().filter(|s| s.state != "deleting" && (user.is_empty() || s.user_id == user)).collect();
                own.sort_by(|a, b| a.name.cmp(&b.name));
                this.logins.logins = logins;
                this.logins.sandboxes = own;
                this.logins.loaded = true;
                if me.is_some() && this.me.is_none() {
                    this.me = me;
                }
            },
        );
    }

    fn text_input(&mut self, placeholder: &str, masked: bool, window: &mut Window, cx: &mut Context<Self>) -> Entity<TextInput> {
        let input = cx.new(|cx| {
            let input = TextInput::new(cx, placeholder.to_string());
            if masked { input.masked() } else { input }
        });
        let subscription = cx.subscribe_in(&input, window, |this: &mut Self, _, event: &InputEvent, window, cx| match event {
            InputEvent::Submit => this.save_login(window, cx),
            InputEvent::Cancel => this.close_login_editor(cx),
            InputEvent::Changed => cx.notify(),
            _ => {}
        });
        self.push_subscription(subscription);
        input
    }

    fn field_input(&mut self, field: &LoginField, placeholder: Option<&str>, value: Option<String>, window: &mut Window, cx: &mut Context<Self>) -> Entity<TextInput> {
        let placeholder = placeholder.map(str::to_string).unwrap_or_else(|| if field.kind == "totp" { "JBSW Y3DP EHPK 3PXP".into() } else { String::new() });
        let input = self.text_input(&placeholder, field.kind == "secret", window, cx);
        if let Some(value) = value {
            input.update(cx, |i, cx| i.set_text(value, cx));
        }
        input
    }

    pub fn open_login_editor(&mut self, editing: Editing, window: &mut Window, cx: &mut Context<Self>) {
        let site = self.text_input("github.com", false, window, cx);
        let other_sites = self.text_input("outlook.live.com, login.live.com", false, window, cx);
        let account = self.text_input("", false, window, cx);
        let compose = cx.new(|cx| TextInput::new(cx, "PIN, Customer number, Security answer…"));
        let subscription = cx.subscribe_in(&compose, window, |this: &mut Self, _, event: &InputEvent, window, cx| match event {
            InputEvent::Submit => this.add_draft_field(window, cx),
            InputEvent::Cancel => {
                if let Some(editor) = this.logins.editor.as_mut() {
                    editor.composing = false;
                }
                cx.notify();
            }
            InputEvent::Changed => cx.notify(),
            _ => {}
        });
        self.push_subscription(subscription);
        let mut fields = HashMap::new();
        let mut focus: Option<Entity<TextInput>> = None;
        match &editing {
            Editing::Add => {
                for field in default_fields() {
                    let input = self.field_input(&field, None, None, window, cx);
                    fields.insert(field.name.clone(), input);
                }
                focus = Some(site.clone());
            }
            Editing::Edit(login) => {
                let shown = if login.username.is_empty() { None } else { display_field(&saved_fields(login)) };
                let filled: Vec<String> = filled_fields(login).into_iter().map(|f| f.name).collect();
                for field in saved_fields(login) {
                    let input = if shown.as_ref().is_some_and(|s| s.name == field.name) {
                        self.field_input(&field, None, Some(login.username.clone()), window, cx)
                    } else if filled.contains(&field.name) {
                        self.field_input(&field, Some("Unchanged"), None, window, cx)
                    } else {
                        self.field_input(&field, None, None, window, cx)
                    };
                    fields.insert(field.name.clone(), input);
                }
                other_sites.update(cx, |i, cx| i.set_text(login.other_sites.join(", "), cx));
            }
            Editing::Grant(login) => {
                self.logins.grant = self.logins.sandboxes.iter().find(|s| !login.sandboxes.contains(&s.id)).map(|s| s.id.clone()).unwrap_or_default();
            }
        }
        self.logins.editor = Some(Editor {
            editing,
            via: String::new(),
            draft: default_fields(),
            fields,
            site,
            other_sites,
            account,
            compose,
            composing: false,
            compose_hidden: true,
            opened: HashSet::new(),
            removed: HashSet::new(),
            picks: HashSet::new(),
            saving: false,
            error: None,
        });
        match focus {
            Some(input) => {
                let handle = input.read(cx).focus_handle(cx);
                handle.focus(window, cx);
            }
            None => self.confirm_focus.focus(window, cx),
        }
        cx.notify();
    }

    pub fn close_login_editor(&mut self, cx: &mut Context<Self>) {
        if self.logins.editor.as_ref().is_some_and(|e| e.saving) {
            return;
        }
        self.logins.editor = None;
        self.menu = None;
        cx.notify();
    }

    fn add_draft_field(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(editor) = self.logins.editor.as_ref() else { return };
        let label = editor.compose.read(cx).text().trim().to_string();
        let name = field_name(&label);
        let problem = if name.is_empty() {
            Some("Name the field, for example PIN or Customer number.".to_string())
        } else if editor.draft.iter().any(|f| f.name == name) {
            Some(format!("There is already a {label} field."))
        } else {
            None
        };
        if let Some(problem) = problem {
            if let Some(editor) = self.logins.editor.as_mut() {
                editor.error = Some(problem);
            }
            cx.notify();
            return;
        }
        let field = LoginField::new(&name, &label, if editor.compose_hidden { "secret" } else { "text" }, false);
        let input = self.field_input(&field, None, None, window, cx);
        if let Some(editor) = self.logins.editor.as_mut() {
            editor.fields.insert(name, input);
            editor.draft.push(field);
            editor.composing = false;
            editor.compose_hidden = true;
            editor.error = None;
            editor.compose.update(cx, |i, cx| i.set_text("", cx));
        }
        cx.notify();
    }

    fn field_value(editor: &Editor, field: &LoginField, cx: &Context<Self>) -> String {
        let raw = editor.fields.get(&field.name).map(|i| i.read(cx).text().to_string()).unwrap_or_default();
        if field.kind == "secret" { raw } else { raw.trim().to_string() }
    }

    fn login_body(&self, editor: &Editor, cx: &Context<Self>) -> Result<(Method, String, Option<Value>, String), String> {
        let others = parse_sites(editor.other_sites.read(cx).text());
        match &editor.editing {
            Editing::Add => {
                let site = editor.site.read(cx).text().trim().to_string();
                let sandboxes: Vec<String> = self.logins.sandboxes.iter().filter(|s| editor.picks.contains(&s.id)).map(|s| s.id.clone()).collect();
                let mut body = Map::new();
                if !editor.via.is_empty() {
                    if site.is_empty() {
                        return Err("Enter the site, for example linear.app.".into());
                    }
                    let account = editor.account.read(cx).text().trim().to_string();
                    if account.is_empty() {
                        return Err(format!("Enter the {} account the site signs in with.", provider(&editor.via).map(|p| p.name).unwrap_or(&editor.via)));
                    }
                    body.insert("site".into(), json!(site));
                    body.insert("via".into(), json!(editor.via));
                    body.insert("fields".into(), json!([]));
                    body.insert("values".into(), json!({ "username": account }));
                } else {
                    if site.is_empty() {
                        return Err("Enter the site, for example github.com.".into());
                    }
                    let fields: Vec<LoginField> = editor.draft.clone();
                    if !fields.iter().any(|f| !f.optional) {
                        return Err("Add at least one field.".into());
                    }
                    let mut values = Map::new();
                    for field in &fields {
                        let value = Self::field_value(editor, field, cx);
                        if !value.is_empty() {
                            values.insert(field.name.clone(), json!(value));
                        } else if !field.optional {
                            return Err(format!("Enter the {}.", field.label.to_lowercase()));
                        }
                    }
                    body.insert("site".into(), json!(site));
                    body.insert("fields".into(), serde_json::to_value(&fields).unwrap_or(Value::Null));
                    body.insert("values".into(), Value::Object(values));
                }
                body.insert("sandboxes".into(), json!(sandboxes));
                if !others.is_empty() {
                    body.insert("otherSites".into(), json!(others));
                }
                Ok((Method::POST, "/api/v1/logins".into(), Some(Value::Object(body)), site))
            }
            Editing::Edit(login) => {
                let mut values = Map::new();
                let shown = display_field(&saved_fields(login));
                for field in saved_fields(login) {
                    if editor.removed.contains(&field.name) {
                        values.insert(field.name.clone(), json!(""));
                        continue;
                    }
                    let value = Self::field_value(editor, &field, cx);
                    if shown.as_ref().is_some_and(|s| s.name == field.name) && !login.username.is_empty() {
                        if value.is_empty() {
                            return Err(format!("The {} cannot be empty.", field.label.to_lowercase()));
                        }
                        if value != login.username {
                            values.insert(field.name.clone(), json!(value));
                        }
                        continue;
                    }
                    if !value.is_empty() {
                        values.insert(field.name.clone(), json!(value));
                    }
                }
                let mut changes = Map::new();
                if !values.is_empty() {
                    changes.insert("values".into(), Value::Object(values));
                }
                let host = login_host(&login.site);
                let others: Vec<String> = others.into_iter().filter(|h| *h != host).collect();
                if others.join(",") != login.other_sites.join(",") {
                    changes.insert("otherSites".into(), json!(others));
                }
                let path = format!("/api/v1/logins/{}", api::escape(&login.id));
                Ok((Method::PATCH, path, (!changes.is_empty()).then_some(Value::Object(changes)), login.site.clone()))
            }
            Editing::Grant(login) => {
                if self.logins.grant.is_empty() {
                    return Err("Pick a sandbox.".into());
                }
                Ok((Method::PUT, format!("/api/v1/logins/{}/sandboxes/{}", api::escape(&login.id), api::escape(&self.logins.grant)), None, login.site.clone()))
            }
        }
    }

    pub fn save_login(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(editor) = self.logins.editor.as_ref() else { return };
        if editor.saving {
            return;
        }
        let editing = editor.editing.clone();
        let request = self.login_body(editor, cx);
        let (method, path, body, _) = match request {
            Ok(request) => request,
            Err(problem) => {
                if let Some(editor) = self.logins.editor.as_mut() {
                    editor.error = Some(problem);
                }
                cx.notify();
                return;
            }
        };
        if matches!(editing, Editing::Edit(_)) && body.is_none() {
            self.logins.editor = None;
            cx.notify();
            return;
        }
        if let Some(editor) = self.logins.editor.as_mut() {
            editor.saving = true;
            editor.error = None;
        }
        let grant = self.logins.grant.clone();
        let client = self.client(cx);
        let job = cx.background_executor().spawn(async move {
            let Some(client) = client else { return Err(api_error("Not signed in.")) };
            if method == Method::PUT {
                return client.send::<Value>(method, &path, None).map(|_| None);
            }
            call::<SavedLogin>(&client, method, &path, body).map(Some)
        });
        cx.spawn_in(window, async move |this, cx| {
            let result = job.await;
            this.update(cx, |this, cx| {
                match result {
                    Ok(saved) => {
                        this.logins.editor = None;
                        match (editing, saved) {
                            (Editing::Add, Some(created)) => {
                                let detail = created.sandboxes.is_empty().then(|| "Let a sandbox use it from Used by.".to_string());
                                this.toast(format!("Saved the {} login", site_name(&created.site)), detail, cx);
                                this.logins.reveal = Some(created.id.clone());
                                this.logins.logins.push(created);
                                sort_logins(&mut this.logins.logins);
                            }
                            (Editing::Edit(login), Some(updated)) => {
                                this.toast(format!("Updated the {} login", site_name(&login.site)), None, cx);
                                if let Some(slot) = this.logins.logins.iter_mut().find(|l| l.id == updated.id) {
                                    *slot = updated;
                                }
                            }
                            (Editing::Grant(login), _) => {
                                if let Some(slot) = this.logins.logins.iter_mut().find(|l| l.id == login.id) {
                                    slot.sandboxes.push(grant.clone());
                                }
                                this.toast(format!("{} can use it now", this.sandbox_name(&grant)), Some("Claude there can have ent type this login when a site asks it to sign in.".into()), cx);
                            }
                            _ => {}
                        }
                    }
                    Err(error) => {
                        if let Some(editor) = this.logins.editor.as_mut() {
                            editor.saving = false;
                            editor.error = Some(error.message);
                        }
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub fn delete_login(&mut self, id: String, site: String, window: &mut Window, cx: &mut Context<Self>) {
        let path = format!("/api/v1/logins/{}", api::escape(&id));
        self.run(
            None,
            window,
            cx,
            move |c| match c.delete(&path) {
                Err(e) if e.status == 404 => Ok(()),
                other => other,
            },
            move |this, _, _, cx| {
                this.logins.logins.retain(|l| l.id != id);
                this.toast(format!("Deleted the {site} login"), Some("No sandbox can use it any more.".into()), cx);
            },
        );
    }

    pub fn revoke_login(&mut self, id: String, sandbox: String, window: &mut Window, cx: &mut Context<Self>) {
        let path = format!("/api/v1/logins/{}/sandboxes/{}", api::escape(&id), api::escape(&sandbox));
        self.run(
            None,
            window,
            cx,
            move |c| match c.delete(&path) {
                Err(e) if e.status == 404 => Ok(()),
                other => other,
            },
            move |this, _, _, cx| {
                if let Some(login) = this.logins.logins.iter_mut().find(|l| l.id == id) {
                    login.sandboxes.retain(|s| *s != sandbox);
                }
                this.toast(format!("{} can no longer use it", this.sandbox_name(&sandbox)), Some("Cookies already in that sandbox’s Chrome stay until they expire or you sign out there.".into()), cx);
            },
        );
    }

    pub fn render_logins(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let state = &self.logins;
        let mut column = div().flex().flex_col().gap_3();
        if !state.loaded {
            let message = self.errors.get("logins").cloned();
            return div()
                .text_size(px(13.))
                .text_color(if message.is_some() { theme.danger } else { theme.faint })
                .child(message.unwrap_or_else(|| "Loading…".into()))
                .into_any_element();
        }
        if state.logins.is_empty() {
            column = column.child(
                sui::card("logins-empty", &theme).child(
                    div()
                        .p_8()
                        .flex()
                        .flex_col()
                        .items_center()
                        .gap_2()
                        .child(glyph(Glyph::Key, 24., theme.muted))
                        .child(div().text_size(px(16.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Your password manager is empty"))
                        .child(div().max_w(px(420.)).text_center().text_size(px(13.)).text_color(theme.muted).child("Add a login here and pick the sandboxes that may use it. Logins you save when Claude asks you to sign in show up here too.")),
                ),
            );
        } else {
            let query = self.inputs.settings_search.read(cx).text().to_string();
            let names: HashMap<String, String> = state.sandboxes.iter().map(|s| (s.id.clone(), s.name.clone())).collect();
            let name_of = |id: &str| names.get(id).cloned().unwrap_or_else(|| id.to_string());
            let shown: Vec<SavedLogin> = state.logins.iter().filter(|l| matches_search(l, &query, name_of)).cloned().collect();
            let mut table = sui::card("logins-table", &theme).overflow_hidden().child(table_head(&[("Site", 300.), ("Used by", 0.), ("Last refreshed", 110.), ("Actions", 64.)], &theme).border_t_0());
            if shown.is_empty() {
                table = table.child(div().px_4().py_3().border_t_1().border_color(theme.border).text_size(px(13.)).text_color(theme.muted).child(format!("No login matches “{}”", query.trim())));
            }
            let reveal = self.logins.reveal.take();
            for (i, login) in shown.iter().enumerate() {
                let row = self.login_row(i, login, &names, &theme, cx);
                if reveal.as_deref() != Some(login.id.as_str()) {
                    table = table.child(row);
                    continue;
                }
                // Scroll the new login's row into view, so the toast's "Let a sandbox use it from Used by" points at a row the user can see.
                let drawn: Rc<Cell<Option<Bounds<Pixels>>>> = Rc::default();
                let record = drawn.clone();
                let scroll = self.logins.scroll.clone();
                table = table.child(div().relative().child(row).child(canvas(move |bounds, _, _| record.set(Some(bounds)), |_, _, _, _| {}).absolute().top_0().left_0().size_full()));
                window.on_next_frame(move |window, _| {
                    let Some(row) = drawn.get() else { return };
                    let view = scroll.bounds();
                    let offset = scroll.offset();
                    let shift = if row.bottom() > view.bottom() {
                        view.bottom() - row.bottom()
                    } else if row.top() < view.top() {
                        view.top() - row.top()
                    } else {
                        return;
                    };
                    scroll.set_offset(point(offset.x, offset.y + shift));
                    window.refresh();
                });
            }
            column = column.child(table);
        }
        column = column.child(hint(
            "A login only works in the sandboxes listed next to it. Revoking stops Claude there from typing it again; to sign the sandbox’s Chrome out too, sign out in its desktop.",
            &theme,
        ));
        div().id("logins-scroll").flex_1().min_w_0().min_h_0().overflow_y_scroll().track_scroll(&self.logins.scroll).child(div().pb_10().child(column)).into_any_element()
    }

    fn login_row(&self, i: usize, login: &SavedLogin, names: &HashMap<String, String>, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let theme = *theme;
        let site = site_name(&login.site);
        let creator = login.created_by.as_ref().map(|by| {
            let name = names.get(&by.sandbox_id).cloned().filter(|n| !n.is_empty()).unwrap_or_else(|| if by.sandbox_name.is_empty() { "a sandbox".into() } else { by.sandbox_name.clone() });
            (format!("Created by Claude in {name}"), by.at.clone())
        });
        let via = (!login.via.is_empty()).then(|| {
            let provider = provider(&login.via);
            div()
                .flex()
                .items_center()
                .gap_1()
                .h(px(18.))
                .px_1p5()
                .rounded_full()
                .bg(theme.field)
                .text_size(px(11.))
                .text_color(theme.muted)
                .children(sui::provider_logo(&login.via, 11.))
                .child(provider.map(|p| p.name.to_string()).unwrap_or_else(|| login.via.clone()))
        });
        let site_cell = div()
            .w(px(300.))
            .flex_none()
            .flex()
            .items_start()
            .gap_2p5()
            .child(div().flex_none().size(px(28.)).rounded(px(7.)).bg(theme.field).flex().items_center().justify_center().text_size(px(12.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.muted).child(site_initial(&login.site)))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(div().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(site.clone()))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .text_size(px(12.))
                            .text_color(theme.muted)
                            .child(div().min_w_0().truncate().child(login_account(login)))
                            .when(login.has_totp, |d| d.child(badge("2FA", Tone::Plain, &theme)))
                            .children(via),
                    )
                    .when(!login.other_sites.is_empty(), |d| d.child(div().truncate().text_size(px(12.)).text_color(theme.muted).child(format!("Also {}", login.other_sites.join(", ")))))
                    .when(!login.label.is_empty(), |d| d.child(div().truncate().text_size(px(12.)).text_color(theme.muted).child(login.label.clone())))
                    .when_some(creator, |d, (text, at)| {
                        d.child(div().flex().items_center().gap_1().text_size(px(11.5)).text_color(theme.faint).child(glyph(Glyph::Sparkles, 11., theme.faint)).child(div().truncate().child(format!("{text} · {}", sui::time_ago(Some(&at), self.now)))))
                    }),
            );
        let grantable = self.logins.sandboxes.iter().any(|s| !login.sandboxes.contains(&s.id));
        let grants = div()
            .flex_1()
            .min_w_0()
            .flex()
            .flex_wrap()
            .items_center()
            .gap_1p5()
            .when(login.sandboxes.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child("No sandbox")))
            .children(login.sandboxes.iter().enumerate().map(|(j, sandbox)| {
                let name = names.get(sandbox).cloned().unwrap_or_else(|| sandbox.clone());
                let (id, site, sandbox) = (login.id.clone(), site.clone(), sandbox.clone());
                div()
                    .flex()
                    .items_center()
                    .gap_1()
                    .max_w_full()
                    .min_w_0()
                    .h(px(22.))
                    .pl_2p5()
                    .pr_1()
                    .rounded_full()
                    .bg(theme.field)
                    .border_1()
                    .border_color(theme.border)
                    .text_size(px(12.))
                    .text_color(theme.text)
                    .child(div().min_w_0().truncate().child(name.clone()))
                    .child(
                        div()
                            .id(SharedString::from(format!("login-revoke-{i}-{j}")))
                            .flex_none()
                            .size(px(16.))
                            .flex()
                            .items_center()
                            .justify_center()
                            .rounded(px(4.))
                            .cursor_pointer()
                            .hover(|s| s.bg(theme.hover))
                            .tooltip(move |_, cx| cx.new(|_| sui::Tip(format!("Revoke {name}’s access").into())).into())
                            .child(glyph(Glyph::X, 11., theme.muted))
                            .on_click(cx.listener(move |this, _, window, cx| this.ask(Confirm::RevokeLogin { id: id.clone(), site: site.clone(), sandbox: sandbox.clone() }, window, cx))),
                    )
            }))
            .when(grantable, |d| {
                let login = login.clone();
                d.child(
                    div()
                        .id(("login-grant", i))
                        .size(px(20.))
                        .flex_none()
                        .flex()
                        .items_center()
                        .justify_center()
                        .rounded_full()
                        .border_1()
                        .border_color(theme.border)
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover))
                        .tooltip(|_, cx| cx.new(|_| sui::Tip("Let another sandbox use it".into())).into())
                        .child(glyph(Glyph::Plus, 11., theme.muted))
                        .on_click(cx.listener(move |this, _, window, cx| this.open_login_editor(Editing::Grant(login.clone()), window, cx))),
                )
            });
        let refreshed = if login.refreshed_at.is_empty() { format!("Saved {}", sui::time_ago(Some(&login.created_at), self.now)) } else { sui::time_ago(Some(&login.refreshed_at), self.now) };
        let (edit, delete) = (login.clone(), login.clone());
        div()
            .px_4()
            .py_2p5()
            .flex()
            .items_center()
            .gap_3()
            .border_t_1()
            .border_color(theme.border)
            .child(site_cell)
            .child(grants)
            .child(div().w(px(110.)).flex_none().text_size(px(12.)).text_color(theme.muted).child(refreshed))
            .child(
                div()
                    .w(px(64.))
                    .flex_none()
                    .flex()
                    .justify_end()
                    .gap_0p5()
                    .child(btn(("login-edit", i), "").small().ghost().glyph(Glyph::Pencil).tooltip("Edit login").on_click(cx.listener(move |this, _, window, cx| this.open_login_editor(Editing::Edit(edit.clone()), window, cx))))
                    .child(btn(("login-delete", i), "").small().quiet_danger().glyph(Glyph::Trash).tooltip("Delete login").on_click(cx.listener(move |this, _, window, cx| {
                        this.ask(Confirm::DeleteLogin { id: delete.id.clone(), site: site_name(&delete.site), forgets: forgets_text(&delete) }, window, cx)
                    }))),
            )
            .into_any_element()
    }

    fn checkbox(id: impl Into<gpui::ElementId>, checked: bool, label: impl Into<SharedString>, theme: &Theme) -> gpui::Stateful<gpui::Div> {
        div()
            .id(id.into())
            .flex()
            .items_center()
            .gap_2()
            .cursor_pointer()
            .text_size(px(12.5))
            .text_color(theme.text)
            .child(
                div()
                    .flex_none()
                    .size(px(15.))
                    .rounded(px(4.))
                    .border_1()
                    .border_color(if checked { theme.accent } else { theme.border_strong })
                    .bg(if checked { theme.accent } else { theme.app })
                    .flex()
                    .items_center()
                    .justify_center()
                    .when(checked, |d| d.child(glyph(Glyph::Check, 11., theme.accent_text))),
            )
            .child(label.into())
    }

    fn input_block(&self, label: AnyElement, input: &Entity<TextInput>, mono: bool, hint_text: Option<String>, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let focused = input.read(cx).focus_handle(cx).is_focused(window);
        div()
            .flex()
            .flex_col()
            .gap_1p5()
            .child(label)
            .child(sui::field(input, focused, mono, &theme))
            .when_some(hint_text.filter(|h| !h.is_empty()), |d, h| d.child(hint(h, &theme)))
            .into_any_element()
    }

    fn field_label(&self, field: &LoginField, optional: bool, remove: Option<AnyElement>, theme: &Theme) -> AnyElement {
        div()
            .flex()
            .items_center()
            .gap_1p5()
            .child(sui::label(field.label.clone(), theme))
            .when(optional, |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child("optional")))
            .child(div().flex_1().min_w_0())
            .children(remove)
            .into_any_element()
    }

    fn add_field_link(id: impl Into<gpui::ElementId>, text: String, theme: &Theme) -> gpui::Stateful<gpui::Div> {
        let color = theme.link;
        div().id(id.into()).flex().items_center().gap_1().cursor_pointer().text_size(px(12.5)).text_color(color).hover(|s| s.underline()).child(glyph(Glyph::Plus, 12., color)).child(text)
    }

    fn field_hint(field: &LoginField) -> Option<String> {
        if !field.hint.is_empty() {
            Some(field.hint.clone())
        } else if field.kind == "totp" {
            Some(TOTP_HINT.into())
        } else {
            None
        }
    }

    pub fn render_login_editor(&mut self, window: &mut Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        let theme = *cx.theme();
        let editor = self.logins.editor.as_ref()?;
        let editing = editor.editing.clone();
        let via = editor.via.clone();
        let (title, description, submit, which) = match &editing {
            Editing::Edit(login) => (
                format!("Edit the {} login", site_name(&login.site)),
                if !login.via.is_empty() {
                    format!("This account has no password of its own. Claude signs in with {} and picks this account.", provider(&login.via).map(|p| p.name).unwrap_or(&login.via))
                } else if login.created_by.as_ref().is_some_and(|c| c.generated) {
                    "Claude created this account, and ent made its password. Show it in the dashboard to sign in yourself. Leave a field empty to keep its current value.".into()
                } else {
                    "Leave a field empty to keep its current value. Sandboxes that are signed in stay signed in.".into()
                },
                "Save",
                Glyph::Pencil,
            ),
            Editing::Grant(login) => (format!("Use {} in another sandbox", site_name(&login.site)), format!("Claude in that sandbox can then have ent type {} when the site asks it to sign in.", login_account(login)), "Allow", Glyph::Key),
            Editing::Add if !via.is_empty() => (
                "Add login".into(),
                format!("For an account you sign in to with {}. Claude presses its button and picks this account; ent keeps no password for it.", provider(&via).map(|p| p.name).unwrap_or(&via)),
                "Add login",
                Glyph::Key,
            ),
            Editing::Add => ("Add login".into(), "Add the fields the site asks for. ent types them into a sandbox’s Chrome when Claude there has to sign in. Claude never sees them.".into(), "Add login", Glyph::Key),
        };
        let mut form = div().flex().flex_col().gap_3();
        match &editing {
            Editing::Grant(login) => {
                let options: Vec<(String, String)> = self.logins.sandboxes.iter().filter(|s| !login.sandboxes.contains(&s.id)).map(|s| (s.id.clone(), s.name.clone())).collect();
                let current = self.logins.grant.clone();
                let text = options.iter().find(|o| o.0 == current).map(|o| o.1.clone()).unwrap_or_default();
                form = form.child(div().flex().flex_col().gap_1p5().child(sui::label("Sandbox", &theme)).child(self.select(Pick::Grant, text, options, current, false, false, cx)));
            }
            Editing::Edit(login) => {
                let login = login.clone();
                let shown = if login.username.is_empty() { None } else { display_field(&saved_fields(&login)) };
                let filled: Vec<String> = filled_fields(&login).into_iter().map(|f| f.name).collect();
                for (k, field) in saved_fields(&login).into_iter().enumerate() {
                    let Some(input) = self.logins.editor.as_ref().and_then(|e| e.fields.get(&field.name).cloned()) else { continue };
                    let editor = self.logins.editor.as_ref()?;
                    if shown.as_ref().is_some_and(|s| s.name == field.name) {
                        let label = self.field_label(&field, false, None, &theme);
                        form = form.child(self.input_block(label, &input, field.kind == "totp", Self::field_hint(&field), window, cx));
                    } else if filled.contains(&field.name) {
                        let removed = editor.removed.contains(&field.name);
                        let label = self.field_label(&field, false, None, &theme);
                        let toggle_name = field.name.clone();
                        form = form.child(self.input_block(label, &input, field.kind == "totp", Self::field_hint(&field), window, cx));
                        if field.optional {
                            form = form.child(Self::checkbox(("login-remove", k), removed, format!("Remove the {}", field.label), &theme).on_click(cx.listener(move |this, _, _, cx| {
                                if let Some(editor) = this.logins.editor.as_mut() {
                                    if !editor.removed.remove(&toggle_name) {
                                        editor.removed.insert(toggle_name.clone());
                                    }
                                }
                                cx.notify();
                            })));
                        }
                    } else if field.optional && field.kind == "totp" && !editor.opened.contains(&field.name) {
                        let name = field.name.clone();
                        form = form.child(Self::add_field_link(("login-open", k), format!("Add a {}", field.label), &theme).on_click(cx.listener(move |this, _, _, cx| {
                            if let Some(editor) = this.logins.editor.as_mut() {
                                editor.opened.insert(name.clone());
                            }
                            cx.notify();
                        })));
                    } else {
                        let label = self.field_label(&field, field.optional, None, &theme);
                        form = form.child(self.input_block(label, &input, field.kind == "totp", Self::field_hint(&field), window, cx));
                    }
                }
                let other = self.logins.editor.as_ref()?.other_sites.clone();
                form = form.child(self.other_sites_block(&other, window, cx));
            }
            Editing::Add => {
                let editor = self.logins.editor.as_ref()?;
                let (site, account, other, compose) = (editor.site.clone(), editor.account.clone(), editor.other_sites.clone(), editor.compose.clone());
                let draft = editor.draft.clone();
                let opened = editor.opened.clone();
                let composing = editor.composing;
                let compose_hidden = editor.compose_hidden;
                let picks = editor.picks.clone();
                let fields = editor.fields.clone();
                site.update(cx, |i, cx| i.set_placeholder(if via.is_empty() { "github.com" } else { "linear.app" }, cx));
                let mut pills = div().flex().flex_wrap().gap_1p5();
                for (k, (host, name)) in std::iter::once(("", "Password")).chain(PROVIDERS.iter().map(|p| (p.host, p.name))).enumerate() {
                    let selected = via == host;
                    let hover = theme.hover;
                    pills = pills.child(
                        div()
                            .id(("login-via", k))
                            .h(px(28.))
                            .px_2p5()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .rounded(px(7.))
                            .border_1()
                            .border_color(if selected { theme.text } else { theme.border_strong })
                            .bg(if selected { theme.selected } else { theme.control })
                            .text_size(px(12.5))
                            .text_color(theme.text)
                            .cursor_pointer()
                            .hover(move |s| s.bg(hover))
                            .child(match sui::provider_logo(host, 14.) {
                                Some(logo) => logo,
                                None => glyph(Glyph::Key, 13., theme.muted).into_any_element(),
                            })
                            .child(name)
                            .on_click(cx.listener(move |this, _, _, cx| {
                                if let Some(editor) = this.logins.editor.as_mut() {
                                    editor.via = host.to_string();
                                    editor.error = None;
                                }
                                cx.notify();
                            })),
                    );
                }
                form = form.child(div().flex().flex_col().gap_1p5().child(sui::label("Signs in with", &theme)).child(pills));
                form = form.child(self.input_block(sui::label("Site", &theme).into_any_element(), &site, false, None, window, cx));
                if let Some(p) = provider(&via) {
                    let label = div().child(sui::label("Account", &theme)).into_any_element();
                    form = form.child(self.input_block(label, &account, false, Some(format!("The {} account this site signs in with, such as {}.", p.name, p.example)), window, cx));
                } else {
                    let removable = draft.len() > 1;
                    for (k, field) in draft.iter().enumerate() {
                        let Some(input) = fields.get(&field.name).cloned() else { continue };
                        if field.optional && field.kind == "totp" && !opened.contains(&field.name) {
                            let name = field.name.clone();
                            form = form.child(Self::add_field_link(("login-open", k), format!("Add a {}", field.label), &theme).on_click(cx.listener(move |this, _, _, cx| {
                                if let Some(editor) = this.logins.editor.as_mut() {
                                    editor.opened.insert(name.clone());
                                }
                                cx.notify();
                            })));
                            continue;
                        }
                        let remove = removable.then(|| {
                            let name = field.name.clone();
                            sui::link_text(("login-field-remove", k), "Remove", &theme)
                                .text_size(px(12.))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    if let Some(editor) = this.logins.editor.as_mut() {
                                        editor.draft.retain(|f| f.name != name);
                                    }
                                    cx.notify();
                                }))
                                .into_any_element()
                        });
                        let label = self.field_label(field, field.optional, remove, &theme);
                        form = form.child(self.input_block(label, &input, field.kind == "totp", Self::field_hint(field), window, cx));
                    }
                    if composing {
                        let focused = compose.read(cx).focus_handle(cx).is_focused(window);
                        form = form.child(
                            div()
                                .flex()
                                .flex_col()
                                .gap_1p5()
                                .child(sui::label("New field", &theme))
                                .child(div().flex().gap_2().child(div().flex_1().min_w_0().child(sui::field(&compose, focused, false, &theme))).child(btn("login-compose-add", "Add").small().on_click(cx.listener(|this, _, window, cx| this.add_draft_field(window, cx)))))
                                .child(Self::checkbox("login-compose-hidden", compose_hidden, "Hide what I type, like a password", &theme).on_click(cx.listener(move |this, _, _, cx| {
                                    if let Some(editor) = this.logins.editor.as_mut() {
                                        editor.compose_hidden = !compose_hidden;
                                    }
                                    cx.notify();
                                }))),
                        );
                    } else {
                        form = form.child(Self::add_field_link("login-compose", "Add a field".into(), &theme).on_click(cx.listener(move |this, _, window, cx| {
                            if let Some(editor) = this.logins.editor.as_mut() {
                                editor.composing = true;
                                editor.error = None;
                                let handle = editor.compose.read(cx).focus_handle(cx);
                                handle.focus(window, cx);
                            }
                            cx.notify();
                        })));
                    }
                }
                form = form.child(self.other_sites_block(&other, window, cx));
                let own = self.logins.sandboxes.clone();
                form = form.child(
                    div()
                        .flex()
                        .flex_col()
                        .gap_1p5()
                        .child(sui::label("Sandboxes that may use it", &theme))
                        .child(if own.is_empty() {
                            hint("You have no sandboxes yet. Save it now and let a sandbox use it later from this page.", &theme).into_any_element()
                        } else {
                            div()
                                .flex()
                                .flex_wrap()
                                .gap_x_4()
                                .gap_y_2()
                                .children(own.into_iter().enumerate().map(|(k, sandbox)| {
                                    let checked = picks.contains(&sandbox.id);
                                    let id = sandbox.id.clone();
                                    Self::checkbox(("login-pick", k), checked, sandbox.name.clone(), &theme).on_click(cx.listener(move |this, _, _, cx| {
                                        if let Some(editor) = this.logins.editor.as_mut() {
                                            if !editor.picks.remove(&id) {
                                                editor.picks.insert(id.clone());
                                            }
                                        }
                                        cx.notify();
                                    }))
                                }))
                                .into_any_element()
                        }),
                );
            }
        }
        let editor = self.logins.editor.as_ref()?;
        let saving = editor.saving;
        form = form.children(sui::error_text(editor.error.as_ref(), &theme));
        let size = window.viewport_size();
        let max_height = (size.height - px(180.)).max(px(240.));
        let dialog = div()
            .id("login-editor")
            .occlude()
            .w(px(520.))
            .max_h(max_height)
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_2xl()
            .flex()
            .flex_col()
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .track_focus(&self.confirm_focus)
            .on_key_down(cx.listener(|this, event: &KeyDownEvent, _, cx| {
                if event.keystroke.key == "escape" && this.menu.is_none() {
                    this.close_login_editor(cx);
                }
            }))
            .child(
                div()
                    .p_5()
                    .pb_3()
                    .flex()
                    .items_start()
                    .gap_3()
                    .child(div().flex_none().size(px(34.)).rounded(px(9.)).bg(theme.field).flex().items_center().justify_center().child(glyph(which, 16., theme.text)))
                    .child(
                        div()
                            .flex_1().min_w_0()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(div().text_size(px(15.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(title))
                            .child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(description)),
                    ),
            )
            .child(div().id("login-editor-body").flex_1().min_w_0().min_h_0().overflow_y_scroll().px_5().pb_4().child(form))
            .child(
                div()
                    .px_5()
                    .py_3()
                    .border_t_1()
                    .border_color(theme.border)
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0())
                    .child(btn("login-cancel", "Cancel").ghost().disabled(saving).on_click(cx.listener(|this, _, _, cx| this.close_login_editor(cx))))
                    .child({
                        let button = btn("login-submit", submit).primary().busy(saving);
                        let button = if matches!(editing, Editing::Add) && !saving { button.glyph(Glyph::Plus) } else { button };
                        button.on_click(cx.listener(|this, _, window, cx| this.save_login(window, cx)))
                    }),
            );
        Some(overlay("login-editor-overlay", size, &theme, cx.listener(|this, _, _, cx| this.close_login_editor(cx)), dialog.into_any_element()))
    }

    fn other_sites_block(&self, input: &Entity<TextInput>, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let label = div().flex().items_center().gap_1p5().child(sui::label("Also signs in on", &theme)).child(div().text_size(px(12.)).text_color(theme.faint).child("optional")).into_any_element();
        self.input_block(label, input, false, Some("Other addresses of the same account. Claude gets this login there too without asking you.".into()), window, cx)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hosts_and_names_match_the_dashboard() {
        assert_eq!(login_host("https://www.Example.com:8443/login?x=1"), "example.com");
        assert_eq!(parse_sites("outlook.live.com, login.live.com outlook.live.com"), vec!["outlook.live.com", "login.live.com"]);
        assert_eq!(field_name("Customer number"), "customer_number");
        assert_eq!(site_name("https://www.github.com/login"), "github.com");
        assert_eq!(site_initial("www.github.com"), "G");
    }

    #[test]
    fn describes_what_deleting_forgets() {
        let login = SavedLogin { filled: Some(vec!["username".into(), "password".into()]), ..Default::default() };
        assert_eq!(forgets_text(&login), "ent forgets the username or email and password of this login.");
        assert_eq!(login_account(&SavedLogin { username: "ada".into(), ..Default::default() }), "ada");
    }
}
