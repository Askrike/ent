use std::collections::{HashMap, HashSet};

use gpui::{AnyElement, Context, Entity, Focusable, FontWeight, SharedString, Window, div, prelude::*, px};
use crate::input::TextInput;
use serde_json::json;
use ureq::http::Method;

use crate::api;
use crate::settings_page::{Confirm, Pick, SettingsPage, call, fetch};
use crate::settings_types::*;
use crate::settings_ui::{self as sui, Glyph, Tone, badge, btn, glyph, hint};
use crate::theme::ActiveTheme;

pub const ACCOUNT_NAME_LIMIT: usize = 16;

#[derive(Clone, PartialEq)]
pub enum Panel {
    Key(String, String),
    Add(String),
}

#[derive(Default)]
pub struct AppsState {
    pub list: Option<AppsList>,
    pub slack: Option<SlackStatus>,
    pub sandboxes: Vec<MySandbox>,
    pub category: String,
    pub panel: Option<Panel>,
    pub busy: HashSet<String>,
    pub errors: HashMap<String, String>,
}

pub fn account_label(name: &str, account: &str) -> String {
    if account.is_empty() { name.to_string() } else { format!("{name} ({account})") }
}

pub fn connections(app: &AppEntry) -> Vec<AppConnection> {
    app.connections.clone().unwrap_or_else(|| app.connection.clone().into_iter().collect())
}

pub fn lists_accounts(app: &AppEntry) -> bool {
    let all = connections(app);
    all.len() > 1 || all.iter().any(|c| !c.account.is_empty())
}

pub fn takes_personal_key(app: &AppEntry) -> bool {
    app.auth.kind == "key" && !app.auth.shared
}

fn connects_itself(app: &AppEntry) -> bool {
    app.auth.kind == "none" || (app.auth.kind == "key" && app.auth.shared)
}

pub fn valid_account_name(name: &str) -> bool {
    name.len() <= ACCOUNT_NAME_LIMIT && name.chars().next().is_some_and(|c| c.is_ascii_lowercase()) && name.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
}

pub fn tool_prefix(id: &str) -> String {
    id.replace('-', "")
}

pub fn app_status(app: &AppEntry) -> Option<(String, Tone)> {
    if !app.enabled {
        return Some(("Turned off by an admin".into(), Tone::Plain));
    }
    if !app.needs_admin.is_empty() {
        return Some(("Needs an admin".into(), Tone::Warn));
    }
    let all = connections(app);
    let signed_out = all.iter().filter(|c| c.status == "needs_reauth").count();
    if signed_out > 0 && all.len() > 1 {
        let label = match (signed_out == all.len(), signed_out) {
            (true, 2) => "Both accounts need sign-in again".to_string(),
            (true, n) => format!("All {n} accounts need sign-in again"),
            (false, 1) => format!("1 of {} accounts needs sign-in again", all.len()),
            (false, n) => format!("{n} of {} accounts need sign-in again", all.len()),
        };
        return Some((label, Tone::Warn));
    }
    if signed_out > 0 {
        return Some(("Needs sign-in again".into(), Tone::Warn));
    }
    if all.len() > 1 {
        return Some((format!("Connected · {} accounts", all.len()), Tone::Success));
    }
    if all.first().is_some_and(|c| c.status == "connected") {
        let tools = all[0].tools;
        return Some((if tools > 0 { format!("Connected · {tools} {}", if tools == 1 { "tool" } else { "tools" }) } else { "Connected".into() }, Tone::Success));
    }
    None
}

pub fn connection_actions(app: &AppEntry, connection: &AppConnection) -> Vec<&'static str> {
    if connects_itself(app) {
        return Vec::new();
    }
    if !app.ready {
        return vec!["disconnect"];
    }
    if connection.status == "needs_reauth" {
        return vec![if takes_personal_key(app) { "key" } else { "reconnect" }, "disconnect"];
    }
    vec!["disconnect"]
}

pub fn app_actions(app: &AppEntry) -> Vec<&'static str> {
    if connects_itself(app) {
        return Vec::new();
    }
    let all = connections(app);
    if !app.ready {
        return if !all.is_empty() && !lists_accounts(app) { vec!["disconnect"] } else { Vec::new() };
    }
    if all.is_empty() {
        return vec![if takes_personal_key(app) { "key" } else { "connect" }];
    }
    if lists_accounts(app) {
        return vec!["add"];
    }
    let mut actions = connection_actions(app, &all[0]);
    if all[0].status == "connected" {
        actions.push("add");
    }
    actions
}

fn is_connected(app: &AppEntry) -> bool {
    app.enabled && !connections(app).is_empty()
}

fn waits_for_setup(app: &AppEntry) -> bool {
    app.enabled && !app.needs_admin.is_empty() && connections(app).is_empty()
}

fn matches_query(app: &AppEntry, query: &str) -> bool {
    let words: Vec<String> = query.to_lowercase().split_whitespace().map(str::to_string).collect();
    let haystack = [app.name.as_str(), app.id.as_str(), app.description.as_str(), app.category.as_str(), app.domain.as_str()].iter().filter(|s| !s.is_empty()).cloned().collect::<Vec<_>>().join(" ").to_lowercase();
    words.iter().all(|w| haystack.contains(w.as_str()))
}

pub fn group_apps(apps: &[AppEntry], query: &str) -> Vec<(String, String, Vec<AppEntry>)> {
    let shown: Vec<&AppEntry> = apps.iter().filter(|a| matches_query(a, query)).collect();
    let by_name = |list: &mut Vec<AppEntry>| list.sort_by(|a, b| a.name.cmp(&b.name));
    let mut setup: Vec<AppEntry> = shown.iter().filter(|a| waits_for_setup(a)).map(|a| (*a).clone()).collect();
    let mut connected: Vec<AppEntry> = shown.iter().filter(|a| is_connected(a)).map(|a| (*a).clone()).collect();
    by_name(&mut setup);
    by_name(&mut connected);
    let mut categories: Vec<(String, Vec<AppEntry>)> = Vec::new();
    for app in shown {
        if is_connected(app) || waits_for_setup(app) {
            continue;
        }
        let category = if app.category.is_empty() { "Other".to_string() } else { app.category.clone() };
        match categories.iter_mut().find(|(c, _)| *c == category) {
            Some((_, list)) => list.push(app.clone()),
            None => categories.push((category, vec![app.clone()])),
        }
    }
    categories.sort_by(|a, b| a.0.cmp(&b.0));
    let mut groups = Vec::new();
    if !setup.is_empty() {
        groups.push(("setup".to_string(), "Set up for your team".to_string(), setup));
    }
    if !connected.is_empty() {
        groups.push(("connected".to_string(), "Connected".to_string(), connected));
    }
    for (category, mut list) in categories {
        by_name(&mut list);
        groups.push((format!("category:{category}"), category, list));
    }
    groups
}

fn with_all_apps(groups: Vec<(String, String, Vec<AppEntry>)>) -> Vec<(String, String, Vec<AppEntry>)> {
    let pinned: Vec<_> = groups.iter().filter(|g| g.0 == "setup" || g.0 == "connected").cloned().collect();
    let mut rest: Vec<AppEntry> = groups.into_iter().filter(|g| g.0 != "setup" && g.0 != "connected").flat_map(|g| g.2).collect();
    rest.sort_by(|a, b| a.name.cmp(&b.name));
    if rest.is_empty() {
        return pinned;
    }
    let title = if pinned.is_empty() { "All apps" } else { "More apps" };
    let mut out = pinned;
    out.push(("all".into(), title.into(), rest));
    out
}

pub const ADMIN_APPS_HINT: &str = "Turn apps on or off for everyone, set them up and add custom apps in";

pub fn empty_apps_hint(admin: bool, searching: bool) -> &'static str {
    match (searching, admin) {
        (true, true) => "Try another name, or turn the app on in Admin → Apps in the dashboard.",
        (true, false) => "Try another name, or ask an admin to turn on the app you need.",
        (false, true) => "Turn apps on in Admin → Apps in the dashboard.",
        (false, false) => "Ask an admin to turn on the app you need.",
    }
}

pub fn authorize_path(app: &str, account: &str) -> String {
    let mut query = Vec::new();
    if !account.is_empty() {
        query.push(format!("account={}", api::escape(account)));
    }
    query.push(format!("return={}", api::escape(&format!("/settings/apps?connect={}", api::escape(app)))));
    format!("/api/v1/apps/{}/authorize?{}", api::escape(app), query.join("&"))
}

fn host_of(url: &str) -> String {
    let rest = url.split("://").nth(1).unwrap_or_default();
    let host = rest.split(['/', '?', '#']).next().unwrap_or_default();
    host.strip_prefix("www.").unwrap_or(host).to_string()
}

impl SettingsPage {
    pub fn load_apps(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("apps"),
            window,
            cx,
            |c| {
                let list = fetch::<AppsList>(c, "/api/v1/apps")?;
                let slack = fetch::<SlackStatus>(c, "/api/v1/slack").ok();
                let sandboxes = fetch::<Vec<MySandbox>>(c, "/api/v1/sandboxes?scope=mine").unwrap_or_default();
                Ok((list, slack, sandboxes))
            },
            |this, (list, slack, sandboxes), _, _| {
                this.apps.list = Some(list);
                this.apps.slack = slack;
                this.apps.sandboxes = sandboxes;
            },
        );
    }

    fn app_task(&mut self, app: String, window: &mut Window, cx: &mut Context<Self>, work: impl FnOnce(&api::Client) -> api::ApiResult<AppEntry> + Send + 'static, toast: (String, String)) {
        self.apps.busy.insert(app.clone());
        self.apps.errors.remove(&app);
        let client = self.client(cx);
        let job = cx.background_executor().spawn(async move { client.ok_or_else(|| crate::settings_page::api_error("Not signed in.")).and_then(|c| work(&c)) });
        cx.spawn_in(window, async move |this, cx| {
            let result = job.await;
            this.update(cx, |this, cx| {
                this.apps.busy.remove(&app);
                match result {
                    Ok(next) => {
                        if let Some(list) = this.apps.list.as_mut() {
                            if let Some(slot) = list.apps.iter_mut().find(|a| a.id == next.id) {
                                *slot = next;
                            }
                        }
                        this.apps.panel = None;
                        this.inputs.app_key.update(cx, |i, cx| i.set_text("", cx));
                        this.inputs.app_account.update(cx, |i, cx| i.set_text("", cx));
                        this.toast(toast.0, Some(toast.1), cx);
                    }
                    Err(error) => {
                        this.apps.errors.insert(app, error.message);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn app_by_id(&self, id: &str) -> Option<AppEntry> {
        self.apps.list.as_ref().and_then(|l| l.apps.iter().find(|a| a.id == id).cloned())
    }

    fn save_app_key(&mut self, app_id: String, account: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(app) = self.app_by_id(&app_id) else { return };
        let key = self.inputs.app_key.read(cx).text().trim().to_string();
        if key.is_empty() {
            self.apps.errors.insert(app_id, "Paste the key first.".into());
            cx.notify();
            return;
        }
        let path = format!("/api/v1/apps/{}/key", api::escape(&app.id));
        let body = if account.is_empty() { json!({ "key": key }) } else { json!({ "key": key, "account": account }) };
        let toast = (format!("Connected {}", account_label(&app.name, &account)), "Claude can use it in your sandboxes now, also in sessions that are already running.".to_string());
        self.app_task(app.id.clone(), window, cx, move |c| call::<AppEntry>(c, Method::POST, &path, Some(body)), toast);
    }

    pub fn submit_app_key(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        match self.apps.panel.clone() {
            Some(Panel::Key(app, account)) => self.save_app_key(app, account, window, cx),
            Some(Panel::Add(_)) => self.submit_app_account(window, cx),
            None => {}
        }
    }

    pub fn submit_app_account(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(Panel::Add(app_id)) = self.apps.panel.clone() else { return };
        let Some(app) = self.app_by_id(&app_id) else { return };
        let name = self.inputs.app_account.read(cx).text().trim().to_lowercase();
        let problem = if name.is_empty() {
            Some("Give the account a name.".to_string())
        } else if !valid_account_name(&name) {
            Some(format!("Use up to {ACCOUNT_NAME_LIMIT} lowercase letters and digits, starting with a letter."))
        } else if connections(&app).iter().any(|c| c.account == name) {
            Some(format!("You already have a {} account called {name}.", app.name))
        } else {
            None
        };
        if let Some(problem) = problem {
            self.apps.errors.insert(app_id, problem);
            cx.notify();
            return;
        }
        if takes_personal_key(&app) {
            self.save_app_key(app_id, name, window, cx);
            return;
        }
        let path = authorize_path(&app.id, &name);
        self.open_url(&path, cx);
        self.apps.panel = None;
        cx.notify();
    }

    pub fn disconnect_app(&mut self, app: String, name: String, account: String, window: &mut Window, cx: &mut Context<Self>) {
        let label = account_label(&name, &account);
        let path = if account.is_empty() { format!("/api/v1/apps/{}/connection", api::escape(&app)) } else { format!("/api/v1/apps/{}/connection?account={}", api::escape(&app), api::escape(&account)) };
        self.run(None, window, cx, move |c| c.delete(&path), move |this, _, window, cx| {
            this.toast(format!("Disconnected {label}"), Some("Claude in your sandboxes no longer has its tools.".into()), cx);
            this.load_apps(window, cx);
        });
    }

    pub fn unlink_slack(&mut self, team: String, user: String, window: &mut Window, cx: &mut Context<Self>) {
        let path = format!("/api/v1/slack/links/{}/{}", api::escape(&team), api::escape(&user));
        self.run(None, window, cx, move |c| c.delete(&path), |this, _, window, cx| {
            this.toast("Unlinked your Slack account", None, cx);
            this.load_apps(window, cx);
        });
    }

    pub fn set_slack_default(&mut self, team: String, user: String, sandbox: String, window: &mut Window, cx: &mut Context<Self>) {
        let path = format!("/api/v1/slack/links/{}/{}", api::escape(&team), api::escape(&user));
        let key = format!("slack:{team}:{user}");
        let chosen = sandbox.clone();
        self.run(Some(&key), window, cx, move |c| call::<Vec<SlackLink>>(c, Method::PUT, &path, Some(json!({ "defaultSandbox": sandbox }))), move |this, links, _, cx| {
            if let Some(slack) = this.apps.slack.as_mut() {
                slack.links = links;
            }
            this.toast(if chosen.is_empty() { "Slack requests go to your latest sandbox".to_string() } else { format!("Slack requests go to {chosen}") }, None, cx);
        });
    }

    pub fn settings_search_box(&self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        self.search_box(&self.inputs.settings_search, window, cx)
    }

    fn search_box(&self, input: &Entity<TextInput>, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let focused = input.read(cx).focus_handle(cx).is_focused(window);
        div()
            .w(px(240.))
            .flex_none()
            .flex()
            .items_center()
            .gap_2()
            .px_2p5()
            .h(px(32.))
            .rounded(px(8.))
            .border_1()
            .border_color(if focused { theme.focus_ring } else { theme.border_strong })
            .bg(theme.app)
            .text_size(px(13.))
            .child(glyph(Glyph::Search, 14., theme.faint))
            .child(div().flex_1().min_w_0().child(input.clone()))
            .into_any_element()
    }

    pub fn render_apps(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let Some(list) = self.apps.list.clone() else {
            let message = self.errors.get("apps").cloned();
            return div().text_size(px(13.)).text_color(if message.is_some() { theme.danger } else { theme.faint }).child(message.unwrap_or_else(|| "Loading…".into())).into_any_element();
        };
        let query = self.inputs.settings_search.read(cx).text().to_string();
        let every_group = group_apps(&list.apps, "");
        let all_groups = if query.trim().is_empty() { every_group.clone() } else { group_apps(&list.apps, &query) };
        if !self.apps.category.is_empty() && !every_group.iter().any(|g| g.0 == self.apps.category) {
            self.apps.category.clear();
        }
        let groups = if self.apps.category.is_empty() { with_all_apps(all_groups.clone()) } else { all_groups.iter().filter(|g| g.0 == self.apps.category).cloned().collect() };
        let mut column = div().flex().flex_col().gap_5();
        let total: usize = all_groups.iter().map(|g| g.2.len()).sum();
        let slack_shown = self.apps.slack.as_ref().is_some_and(|s| s.configured && !s.installations.is_empty());
        let needle = query.trim().to_lowercase();
        let slack_matches = self.apps.category.is_empty() && slack_shown && (needle.is_empty() || "slack".contains(&needle) || needle.contains("slack"));
        if every_group.len() >= 2 && !(total == 0 && !needle.is_empty()) {
            let mut chips = div().flex().flex_wrap().gap_1p5();
            let chip = |key: String, title: String, count: usize, current: &str, cx: &mut Context<Self>| {
                let selected = current == key;
                let hover = theme.hover;
                div()
                    .id(SharedString::from(format!("apps-chip-{key}")))
                    .h(px(28.))
                    .px_3()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .rounded_full()
                    .border_1()
                    .border_color(if selected { theme.text } else { theme.border_strong })
                    .bg(if selected { theme.selected } else { theme.control })
                    .text_size(px(12.5))
                    .text_color(theme.text)
                    .cursor_pointer()
                    .hover(move |s| s.bg(hover))
                    .child(title)
                    .child(div().text_color(theme.faint).child(count.to_string()))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.apps.category = key.clone();
                        cx.notify();
                    }))
            };
            let current = self.apps.category.clone();
            chips = chips.child(chip(String::new(), "All".into(), total, &current, cx));
            for (key, title, _) in &every_group {
                let count = all_groups.iter().find(|g| g.0 == *key).map_or(0, |g| g.2.len());
                chips = chips.child(chip(key.clone(), title.clone(), count, &current, cx));
            }
            column = column.child(chips);
        }
        if slack_matches {
            column = column.child(self.slack_card(cx));
        }
        if groups.is_empty() && !slack_matches {
            column = column.child(
                sui::card("apps-empty", &theme).child(
                    div()
                        .p_8()
                        .flex()
                        .flex_col()
                        .items_center()
                        .gap_2()
                        .child(glyph(Glyph::Plug, 20., theme.muted))
                        .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(if query.is_empty() { "No apps yet".to_string() } else { format!("No app matches “{query}”") }))
                        .child(div().text_size(px(12.5)).text_color(theme.muted).child(empty_apps_hint(list.admin, !query.is_empty()))),
                ),
            );
        }
        for (key, title, apps) in groups {
            let mut grid = div().flex().flex_col().gap_3();
            for (row, pair) in apps.chunks(3).enumerate() {
                let mut line = div().flex().items_start().gap_3();
                for app in pair {
                    line = line.child(div().flex_1().min_w_0().child(self.app_tile(app, window, cx)));
                }
                for _ in pair.len()..3 {
                    line = line.child(div().flex_1().min_w_0());
                }
                grid = grid.child(line.id(SharedString::from(format!("apps-{key}-{row}"))));
            }
            column = column.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_2p5()
                    .child(div().flex().items_center().gap_2().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title).child(div().font_weight(FontWeight::NORMAL).text_color(theme.faint).child(apps.len().to_string())))
                    .child(grid),
            );
        }
        if list.admin {
            column = column.child(
                div()
                    .flex()
                    .flex_wrap()
                    .items_center()
                    .gap_1()
                    .text_size(px(12.5))
                    .text_color(theme.muted)
                    .child(ADMIN_APPS_HINT)
                    .child(sui::link_text("apps-admin-link", "Admin → Apps", &theme).on_click(cx.listener(|this, _, _, cx| this.open_url("/admin/apps", cx))))
                    .child("in the dashboard."),
            );
        }
        div().id("apps-scroll").flex_1().min_w_0().min_h_0().overflow_y_scroll().child(div().pb_10().child(column)).into_any_element()
    }

    fn action_buttons(&self, app: &AppEntry, actions: Vec<&'static str>, connection: Option<&AppConnection>, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let account = connection.map(|c| c.account.clone()).unwrap_or_default();
        let key_open = self.apps.panel == Some(Panel::Key(app.id.clone(), account.clone()));
        let add_open = self.apps.panel == Some(Panel::Add(app.id.clone()));
        actions
            .into_iter()
            .map(|action| {
                let id = SharedString::from(format!("app-{}-{}-{}", app.id, account, action));
                let (app_id, app_name, account) = (app.id.clone(), app.name.clone(), account.clone());
                match action {
                    "connect" | "reconnect" => btn(id, if action == "reconnect" { "Sign in again" } else { "Connect" })
                        .small()
                        .primary()
                        .on_click(cx.listener(move |this, _, _, cx| {
                            let path = authorize_path(&app_id, &account);
                            this.open_url(&path, cx);
                        }))
                        .into_any_element(),
                    "key" => {
                        let label = if connection.is_some() { "New key" } else { "Connect" };
                        let button = btn(id, label).small();
                        let button = if key_open { button } else { button.primary() };
                        button
                            .on_click(cx.listener(move |this, _, window, cx| {
                                let panel = Panel::Key(app_id.clone(), account.clone());
                                this.apps.errors.remove(&app_id);
                                if this.apps.panel.as_ref() == Some(&panel) {
                                    this.apps.panel = None;
                                } else {
                                    this.apps.panel = Some(panel);
                                    this.inputs.app_key.update(cx, |i, cx| i.set_text("", cx));
                                    let focus = this.inputs.app_key.read(cx).focus_handle(cx);
                                    focus.focus(window, cx);
                                }
                                cx.notify();
                            }))
                            .into_any_element()
                    }
                    "add" => btn(id, "Add account")
                        .small()
                        .ghost()
                        .on_click(cx.listener(move |this, _, window, cx| {
                            this.apps.errors.remove(&app_id);
                            if add_open {
                                this.apps.panel = None;
                            } else {
                                this.apps.panel = Some(Panel::Add(app_id.clone()));
                                this.inputs.app_account.update(cx, |i, cx| i.set_text("", cx));
                                this.inputs.app_key.update(cx, |i, cx| i.set_text("", cx));
                                let focus = this.inputs.app_account.read(cx).focus_handle(cx);
                                focus.focus(window, cx);
                            }
                            cx.notify();
                        }))
                        .into_any_element(),
                    _ => btn(id, "Disconnect")
                        .small()
                        .ghost()
                        .on_click(cx.listener(move |this, _, window, cx| this.ask(Confirm::Disconnect { app: app_id.clone(), name: app_name.clone(), account: account.clone() }, window, cx)))
                        .into_any_element(),
                }
            })
            .collect()
    }

    fn key_form(&self, app: &AppEntry, account: &str, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let focused = self.inputs.app_key.read(cx).focus_handle(cx).is_focused(window);
        let (app_id, account_owned) = (app.id.clone(), account.to_string());
        let key_url = app.auth.key_url.clone();
        div()
            .pt_3()
            .mt_1()
            .border_t_1()
            .border_color(theme.border)
            .flex()
            .flex_col()
            .gap_2()
            .child(sui::label(format!("Your {} key", account_label(&app.name, account)), &theme))
            .child(
                div()
                    .flex()
                    .gap_2()
                    .child(div().flex_1().min_w_0().child(sui::field(&self.inputs.app_key, focused, true, &theme)))
                    .child(btn(SharedString::from(format!("app-key-save-{}", app.id)), "Save").primary().busy(self.apps.busy.contains(&app.id)).on_click(cx.listener(move |this, _, window, cx| this.save_app_key(app_id.clone(), account_owned.clone(), window, cx)))),
            )
            .children(sui::error_text(self.apps.errors.get(&app.id), &theme))
            .child(
                div()
                    .flex()
                    .flex_col()
                    .items_start()
                    .gap_0p5()
                    .text_size(px(12.))
                    .line_height(px(17.))
                    .text_color(theme.faint)
                    .child(format!("ent keeps it encrypted on your ent server and checks it with {} first. Claude never sees it.", app.name))
                    .when(!key_url.is_empty(), |d| {
                        let host = host_of(&key_url);
                        let label = format!("Get a key from {}", if host.is_empty() { app.name.clone() } else { host });
                        d.child(sui::link_text(SharedString::from(format!("app-key-url-{}", app.id)), label, &theme).on_click(move |_, _, cx| cx.open_url(&key_url)))
                    }),
            )
            .into_any_element()
    }

    fn add_account_form(&self, app: &AppEntry, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let personal = takes_personal_key(app);
        let name = self.inputs.app_account.read(cx).text().trim().to_lowercase();
        let account_focused = self.inputs.app_account.read(cx).focus_handle(cx).is_focused(window);
        let key_focused = self.inputs.app_key.read(cx).focus_handle(cx).is_focused(window);
        let busy = self.apps.busy.contains(&app.id);
        div()
            .pt_3()
            .mt_1()
            .border_t_1()
            .border_color(theme.border)
            .flex()
            .flex_col()
            .gap_2()
            .child(sui::label(format!("Name for the other {} account", app.name), &theme))
            .child(
                div()
                    .flex()
                    .gap_2()
                    .child(div().flex_1().min_w_0().child(sui::field(&self.inputs.app_account, account_focused, false, &theme)))
                    .when(!personal, |d| d.child(btn(SharedString::from(format!("app-add-connect-{}", app.id)), "Connect").primary().on_click(cx.listener(|this, _, window, cx| this.submit_app_account(window, cx))))),
            )
            .when(personal, |d| {
                d.child(sui::label(format!("Its {} key", app.name), &theme)).child(
                    div()
                        .flex()
                        .gap_2()
                        .child(div().flex_1().min_w_0().child(sui::field(&self.inputs.app_key, key_focused, true, &theme)))
                        .child(btn(SharedString::from(format!("app-add-save-{}", app.id)), "Save").primary().busy(busy).on_click(cx.listener(|this, _, window, cx| this.submit_app_account(window, cx)))),
                )
            })
            .children(sui::error_text(self.apps.errors.get(&app.id), &theme))
            .child(hint(
                if valid_account_name(&name) {
                    format!("Claude gets this account’s tools as {}_{}_…, next to the ones it already has.", tool_prefix(&app.id), name)
                } else {
                    "A short name such as work or personal. Claude gets this account’s tools under that name, next to the ones it already has.".into()
                },
                &theme,
            ))
            .into_any_element()
    }

    fn app_tile(&self, app: &AppEntry, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let status = app_status(app);
        let all = connections(app);
        let accounts = lists_accounts(app);
        let single = if accounts { None } else { all.first().cloned() };
        let connected = app.enabled && all.iter().any(|c| c.status == "connected");
        let panel = self.apps.panel.clone();
        let open = matches!(&panel, Some(Panel::Add(id)) if *id == app.id) || (matches!(&panel, Some(Panel::Key(id, account)) if *id == app.id && account.is_empty()) && takes_personal_key(app) && !accounts);
        let mut tile = sui::card(SharedString::from(format!("app-{}", app.id)), &theme).border_color(if connected { theme.success.opacity(0.35) } else { theme.border }).p_4().gap_2p5();
        tile = tile.child(
            div()
                .flex()
                .items_center()
                .gap_3()
                .child(sui::app_mark(&app.id, &app.name, 36., &theme))
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .flex_col()
                        .child(div().truncate().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(app.name.clone()))
                        .child(div().truncate().text_size(px(12.)).text_color(theme.faint).child(if app.source == "custom" { "Custom app".to_string() } else if app.category.is_empty() { "Other".into() } else { app.category.clone() })),
                ),
        );
        if !app.description.is_empty() {
            tile = tile.child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).line_clamp(2).child(app.description.clone()));
        }
        if let Some(single) = &single {
            if !single.identity.is_empty() {
                tile = tile.child(div().truncate().text_size(px(12.)).text_color(theme.text).child(single.identity.clone()));
            }
            if !single.error.is_empty() {
                tile = tile.child(div().text_size(px(12.)).text_color(theme.warning).child(single.error.clone()));
            }
        }
        if accounts {
            let mut list = div().flex().flex_col().rounded(px(8.)).border_1().border_color(theme.border);
            for (i, connection) in all.iter().enumerate() {
                let actions = self.action_buttons(app, connection_actions(app, connection), Some(connection), cx);
                let key_open = panel == Some(Panel::Key(app.id.clone(), connection.account.clone())) && takes_personal_key(app);
                list = list.child(
                    div()
                        .px_3()
                        .py_2()
                        .flex()
                        .flex_col()
                        .gap_1()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .child(
                                    div()
                                        .flex_1().min_w_0()
                                        .flex()
                                        .flex_col()
                                        .child(div().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(if connection.account.is_empty() { "default".to_string() } else { connection.account.clone() }))
                                        .when(!connection.identity.is_empty(), |d| d.child(div().truncate().text_size(px(12.)).text_color(theme.muted).child(connection.identity.clone()))),
                                )
                                .when(connection.status == "needs_reauth", |d| d.child(badge("Needs sign-in again", Tone::Warn, &theme)))
                                .children(actions),
                        )
                        .when(!connection.error.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.warning).child(connection.error.clone())))
                        .when(key_open, |d| d.child(self.key_form(app, &connection.account, window, cx))),
                );
            }
            tile = tile.child(list);
        }
        let actions = self.action_buttons(app, app_actions(app), single.as_ref(), cx);
        tile = tile.child(
            div()
                .pt_1()
                .flex()
                .flex_wrap()
                .items_center()
                .gap_2()
                .child(match status {
                    Some((label, tone)) => badge(label, tone, &theme).into_any_element(),
                    None => div().into_any_element(),
                })
                .child(div().ml_auto().flex().items_center().gap_2().children(actions)),
        );
        if !open {
            tile = tile.children(sui::error_text(self.apps.errors.get(&app.id), &theme));
        }
        if matches!(&panel, Some(Panel::Key(id, account)) if *id == app.id && account.is_empty()) && takes_personal_key(app) && !accounts {
            tile = tile.child(self.key_form(app, "", window, cx));
        }
        if matches!(&panel, Some(Panel::Add(id)) if *id == app.id) {
            tile = tile.child(self.add_account_form(app, window, cx));
        }
        tile.into_any_element()
    }

    fn slack_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let Some(status) = self.apps.slack.clone() else { return div().into_any_element() };
        let bot = format!("@{}", status.bot_name);
        let linked: HashSet<String> = status.links.iter().map(|l| l.team_id.clone()).collect();
        let missing: Vec<SlackInstallation> = status.installations.iter().filter(|i| !linked.contains(&i.team_id)).cloned().collect();
        let workspace_name = |team: &str, fallback: &str| status.installations.iter().find(|i| i.team_id == team).map(|i| i.team_name.clone()).filter(|n| !n.is_empty()).unwrap_or_else(|| if fallback.is_empty() { team.to_string() } else { fallback.to_string() });
        let link_path = |team: Option<&str>| {
            let mut query = format!("return={}", api::escape("/settings/apps?slack=linked"));
            if let Some(team) = team {
                query.push_str(&format!("&team={}", api::escape(team)));
            }
            let base = if status.link_url.is_empty() { "/api/v1/slack/link".to_string() } else { status.link_url.clone() };
            let base = match base.find("/api/") {
                Some(at) if !base.starts_with('/') => base[at..].to_string(),
                _ => base,
            };
            format!("{base}{}{query}", if base.contains('?') { '&' } else { '?' })
        };
        let section_title = |text: &'static str| div().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(text);
        let mut workspaces = div().flex().flex_col().rounded(px(8.)).border_1().border_color(theme.border);
        for (i, installation) in status.installations.iter().enumerate() {
            let url = (!installation.team_domain.is_empty()).then(|| format!("https://{}.slack.com", installation.team_domain));
            let meta = [
                (!installation.team_domain.is_empty()).then(|| format!("{}.slack.com", installation.team_domain)),
                (!installation.installed_by.is_empty()).then(|| format!("added by {}", installation.installed_by)),
                Some(sui::short_date(&installation.installed_at)).filter(|s| !s.is_empty()),
            ]
            .into_iter()
            .flatten()
            .collect::<Vec<_>>()
            .join(" · ");
            workspaces = workspaces.child(
                div()
                    .px_3()
                    .py_2()
                    .flex()
                    .flex_col()
                    .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                    .child(match url {
                        Some(url) => sui::link_text(("slack-workspace", i), installation.team_name.clone(), &theme).text_size(px(13.)).on_click(move |_, _, cx| cx.open_url(&url)).into_any_element(),
                        None => div().text_size(px(13.)).text_color(theme.text).child(installation.team_name.clone()).into_any_element(),
                    })
                    .child(div().text_size(px(12.)).text_color(theme.faint).child(meta)),
            );
        }
        let mut account = div().flex().flex_col().gap_2().child(
            div()
                .flex()
                .items_center()
                .child(div().flex_1().min_w_0().child(section_title("Your Slack account")))
                .when(!status.links.is_empty() && !missing.is_empty(), |d| {
                    let path = link_path((missing.len() == 1).then(|| missing[0].team_id.as_str()));
                    let label = if missing.len() == 1 { format!("Link {}", missing[0].team_name) } else { "Link another workspace".into() };
                    d.child(btn("slack-link-more", label).small().glyph(Glyph::Link).on_click(cx.listener(move |this, _, _, cx| this.open_url(&path, cx))))
                }),
        );
        if status.links.is_empty() {
            let path = link_path((missing.len() == 1).then(|| missing[0].team_id.as_str()));
            account = account.child(hint(format!("Link your Slack account so {bot} knows which ent account and sandboxes are yours."), &theme)).child(
                div().flex().child(btn("slack-link", "Link your Slack account").primary().glyph(Glyph::Slack).on_click(cx.listener(move |this, _, _, cx| this.open_url(&path, cx)))),
            );
        } else {
            let mut links = div().flex().flex_col().rounded(px(8.)).border_1().border_color(theme.border);
            let mut names: Vec<String> = self.apps.sandboxes.iter().map(|s| s.name.clone()).collect();
            names.sort();
            names.dedup();
            for (i, link) in status.links.iter().enumerate() {
                let team = workspace_name(&link.team_id, &link.team_name);
                let installed = status.installations.iter().any(|x| x.team_id == link.team_id);
                let key = format!("slack:{}:{}", link.team_id, link.slack_user_id);
                let mut choices = names.clone();
                if !link.default_sandbox.is_empty() && !choices.contains(&link.default_sandbox) {
                    choices.insert(0, link.default_sandbox.clone());
                }
                let mut options = vec![(String::new(), "Latest running sandbox".to_string())];
                options.extend(choices.into_iter().map(|n| (n.clone(), n)));
                let text = if link.default_sandbox.is_empty() { "Latest running sandbox".to_string() } else { link.default_sandbox.clone() };
                let select = self.select(Pick::SlackDefault(link.team_id.clone(), link.slack_user_id.clone()), text, options, link.default_sandbox.clone(), false, self.busy.contains(&key), cx);
                let (team_id, user, team_name) = (link.team_id.clone(), link.slack_user_id.clone(), team.clone());
                links = links.child(
                    div()
                        .px_3()
                        .py_2()
                        .flex()
                        .items_center()
                        .gap_3()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .child(
                            div()
                                .flex_1().min_w_0()
                                .flex()
                                .flex_col()
                                .gap_0p5()
                                .child(div().flex().gap_1().text_size(px(13.)).child(div().text_color(theme.text).child(if link.slack_name.is_empty() { link.slack_user_id.clone() } else { link.slack_name.clone() })).child(div().text_color(theme.faint).child(format!("in {team}"))))
                                .when(!installed, |d| d.child(div().text_size(px(12.)).text_color(theme.warning).child(format!("{bot} is not in {team} yet. Ask an admin to add it."))))
                                .children(sui::error_text(self.errors.get(&key), &theme)),
                        )
                        .child(div().text_size(px(12.)).text_color(theme.muted).child("Sandbox"))
                        .child(select)
                        .child(btn(("slack-unlink", i), "Unlink").small().ghost().on_click(cx.listener(move |this, _, window, cx| {
                            this.ask(Confirm::UnlinkSlack { team: team_id.clone(), user: user.clone(), team_name: team_name.clone() }, window, cx)
                        }))),
                );
            }
            account = account.child(links);
        }
        let linked_badge = if status.links.is_empty() { badge("Not linked", Tone::Plain, &theme) } else { badge("Linked", Tone::Success, &theme) };
        let logo = div().flex_none().size(px(38.)).rounded(px(9.)).bg(gpui::white()).border_1().border_color(theme.border).flex().items_center().justify_center().children(sui::provider_logo("slack", 20.));
        sui::card("slack-card", &theme)
            .child(
                sui::card_body()
                    .child(sui::head(
                        Some(logo.into_any_element()),
                        "Slack",
                        vec![linked_badge.into_any_element()],
                        Some("Ask Claude from Slack. It works in your sandbox and posts the answer in the thread. Linked members also give Claude tools to read and post in Slack.".into()),
                        Vec::new(),
                        &theme,
                    ))
                    .child(div().flex().flex_col().gap_2().child(section_title("Workspaces")).child(workspaces))
                    .child(account)
                    .child(sui::code_hint(
                        &[
                            ("Mention ", false),
                            (&format!(" {bot} "), true),
                            (" in a channel after ", false),
                            (&format!(" /invite {bot} "), true),
                            (", or DM it. Start with ", false),
                            (" in <sandbox>: ", true),
                            (" to pick a sandbox. Replies in the thread go to the same Claude session, and Claude posts its answer back there.", false),
                        ],
                        &theme,
                    )),
            )
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn app(kind: &str, connections: Vec<AppConnection>) -> AppEntry {
        AppEntry { id: "linear".into(), name: "Linear".into(), enabled: true, ready: true, auth: AppAuth { kind: kind.into(), ..Default::default() }, connections: Some(connections), ..Default::default() }
    }

    #[test]
    fn actions_follow_the_dashboard() {
        assert_eq!(app_actions(&app("oauth", vec![])), vec!["connect"]);
        assert_eq!(app_actions(&app("key", vec![])), vec!["key"]);
        let connected = AppConnection { status: "connected".into(), tools: 3, ..Default::default() };
        assert_eq!(app_actions(&app("oauth", vec![connected.clone()])), vec!["disconnect", "add"]);
        assert_eq!(app_status(&app("oauth", vec![connected])).unwrap().0, "Connected · 3 tools");
        assert!(valid_account_name("work2"));
        assert!(!valid_account_name("2work"));
        assert_eq!(account_label("Gmail", "work"), "Gmail (work)");
    }

    #[test]
    fn the_status_counts_accounts_that_need_sign_in_again() {
        let ok = AppConnection { status: "connected".into(), tools: 3, ..Default::default() };
        let out = AppConnection { account: "work".into(), status: "needs_reauth".into(), ..Default::default() };
        assert_eq!(app_status(&app("oauth", vec![out.clone()])).unwrap().0, "Needs sign-in again");
        assert_eq!(app_status(&app("oauth", vec![ok.clone(), out.clone()])).unwrap().0, "1 of 2 accounts needs sign-in again");
        assert_eq!(app_status(&app("oauth", vec![out.clone(), out.clone()])).unwrap().0, "Both accounts need sign-in again");
        assert_eq!(app_status(&app("oauth", vec![out.clone(), out.clone(), ok])).unwrap().0, "2 of 3 accounts need sign-in again");
    }

    #[test]
    fn the_empty_hint_tells_admins_where_to_turn_apps_on() {
        assert_eq!(empty_apps_hint(true, false), "Turn apps on in Admin → Apps in the dashboard.");
        assert_eq!(empty_apps_hint(false, false), "Ask an admin to turn on the app you need.");
        assert_eq!(empty_apps_hint(true, true), "Try another name, or turn the app on in Admin → Apps in the dashboard.");
    }

    #[test]
    fn authorize_paths_return_to_the_apps_tab() {
        assert_eq!(authorize_path("gmail", "work"), "/api/v1/apps/gmail/authorize?account=work&return=%2Fsettings%2Fapps%3Fconnect%3Dgmail");
    }
}
