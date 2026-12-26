use std::collections::{HashMap, HashSet};

use gpui::{AnyElement, App, ClipboardItem, Context, Entity, FocusHandle, Focusable, FontWeight, KeyDownEvent, MouseButton, ScrollHandle, SharedString, Subscription, WeakEntity, Window, anchored, deferred, div, point, prelude::*, px};
use serde::de::DeserializeOwned;
use serde_json::{Value, json};
use ureq::http::Method;

use crate::api::{self, ApiError, ApiResult, Client};
use crate::input::{InputEvent, TextInput};
use crate::palette::Command;
use crate::settings::ThemeChoice;
use crate::settings_types::*;
use crate::settings_ui::{self as sui, Glyph, Tone, badge, btn, card, card_body, glyph, head, hint, logo_box};
use crate::store::{Store, StoreEvent, UpdateState};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
use crate::workspace::Workspace;

#[derive(Clone, Copy, PartialEq)]
pub enum SettingsTab {
    General,
    Passwords,
    Apps,
}

#[derive(Clone)]
pub enum Confirm {
    SignOut,
    SignOutEverywhere,
    RemoveClaude { id: String, name: String, body: String },
    DeleteEnv(String),
    RevokeToken { id: String, name: String, connector: bool },
    DeleteLogin { id: String, site: String, forgets: String },
    RevokeLogin { id: String, site: String, sandbox: String },
    Disconnect { app: String, name: String, account: String },
    UnlinkSlack { team: String, user: String, team_name: String },
}

#[derive(Clone, PartialEq)]
pub enum Pick {
    SessionModel,
    AutoStop,
    Timezone,
    TokenExpiry,
    Grant,
    SlackDefault(String, String),
}

pub struct Menu {
    pub pick: Pick,
    pub options: Vec<(String, String)>,
    pub selected: String,
    pub filter: Option<Entity<TextInput>>,
    pub highlight: usize,
}

#[derive(Clone, PartialEq)]
pub enum ClaudeAdd {
    Closed,
    Choose,
    Paste,
    Code(String, String),
}

pub struct Inputs {
    pub git_name: Entity<TextInput>,
    pub git_email: Entity<TextInput>,
    pub env_key: Entity<TextInput>,
    pub env_value: Entity<TextInput>,
    pub token_name: Entity<TextInput>,
    pub claude_code: Entity<TextInput>,
    pub claude_token: Entity<TextInput>,
    pub claude_label: Entity<TextInput>,
    pub settings_search: Entity<TextInput>,
    pub app_account: Entity<TextInput>,
    pub app_key: Entity<TextInput>,
}

const SECTIONS: [(&str, Glyph); 12] = [
    ("Account", Glyph::User),
    ("GitHub", Glyph::GitHub),
    ("Claude Code", Glyph::Asterisk),
    ("Time zone", Glyph::Clock),
    ("Notifications", Glyph::Bell),
    ("Session model", Glyph::Sparkles),
    ("Auto-stop", Glyph::Stop),
    ("ent in sandboxes", Glyph::Sandbox),
    ("Session search", Glyph::Search),
    ("Git identity", Glyph::Branch),
    ("Environment", Glyph::Braces),
    ("API tokens", Glyph::Key),
];

pub const SEARCHABLE: [(&str, &str); 15] = [
    ("Account", "profile sign out log out sign out everywhere username"),
    ("GitHub", "repositories repos clone organization github app pull requests webhook"),
    ("Claude Code", "claude accounts subscription usage limits switch accounts anthropic login"),
    ("Time zone", "timezone clock region schedule times routines"),
    ("Notifications", "alerts desktop notifications turn off mute"),
    ("Session model", "default model opus sonnet haiku fable subagents"),
    ("Auto-stop", "idle sleep shut down cost stop sandboxes"),
    ("ent in sandboxes", "ent cli fan out sandbox tokens skills"),
    ("Session search", "claude search search sessions ai search"),
    ("Git identity", "commit author name email git config"),
    ("Environment", "env environment variables secrets keys"),
    ("API tokens", "api key access token revoke cli scripts"),
    ("This app", "servers sign out theme dark mode light mode version updates"),
    ("Password manager", "passwords saved logins credentials sign in to websites"),
    ("Apps", "connected apps integrations mcp slack connectors"),
];

const TOKEN_EXPIRY: [(&str, &str); 5] = [("", "Never expires"), ("7d", "Expires in 7 days"), ("30d", "Expires in 30 days"), ("90d", "Expires in 90 days"), ("365d", "Expires in 1 year")];

const AUTO_STOP_PRESETS: [&str; 10] = ["never", "30m", "1h", "2h", "4h", "8h", "1d", "3d", "7d", "30d"];

pub struct SettingsPage {
    pub workspace: WeakEntity<Workspace>,
    pub store: Entity<Store>,
    pub tab: SettingsTab,
    pub me: Option<MyUser>,
    pub integrations: Option<FullIntegrations>,
    pub accounts: Option<Vec<ClaudeAccount>>,
    pub accounts_error: Option<String>,
    pub env: Vec<EnvVar>,
    pub tokens: Vec<ApiToken>,
    pub env_failed: bool,
    pub tokens_failed: bool,
    pub repos: Option<Vec<Repo>>,
    pub repos_error: Option<String>,
    pub busy: HashSet<String>,
    pub errors: HashMap<String, String>,
    pub confirm: Option<Confirm>,
    pub menu: Option<Menu>,
    menu_closed: Option<Pick>,
    pub inputs: Inputs,
    pub env_secret: bool,
    env_match: Option<String>,
    pub token_expiry: String,
    pub new_token: Option<ApiToken>,
    pub claude_add: ClaudeAdd,
    pub renaming: Option<String>,
    pub scroll: ScrollHandle,
    pub section_count: usize,
    pending_section: Option<String>,
    failure_title: Option<String>,
    pub confirm_focus: FocusHandle,
    pub menu_focus: FocusHandle,
    pub now: i64,
    pub logins: crate::settings_logins::LoginsState,
    pub apps: crate::settings_apps::AppsState,
    _subscriptions: Vec<Subscription>,
}

pub fn api_error(message: impl Into<String>) -> ApiError {
    ApiError { status: 0, message: message.into(), link: None, fits: None }
}

fn without_nulls(value: Value) -> Value {
    match value {
        Value::Object(map) => Value::Object(map.into_iter().filter(|(_, v)| !v.is_null()).map(|(k, v)| (k, without_nulls(v))).collect()),
        Value::Array(items) => Value::Array(items.into_iter().map(without_nulls).collect()),
        other => other,
    }
}

pub fn call<T: DeserializeOwned>(client: &Client, method: Method, path: &str, body: Option<Value>) -> ApiResult<T> {
    let value: Value = client.send(method, path, body)?;
    serde_json::from_value(without_nulls(value)).map_err(|e| api_error(format!("Unexpected answer from the server: {e}")))
}

pub fn fetch<T: DeserializeOwned>(client: &Client, path: &str) -> ApiResult<T> {
    call(client, Method::GET, path, None)
}

pub fn human_auto_stop(seconds: i64) -> String {
    if seconds <= 0 {
        return "never".into();
    }
    let minutes = (seconds as f64 / 60.).round() as i64;
    let days = minutes / 1440;
    let hours = (minutes % 1440) / 60;
    let rest = minutes % 60;
    let mut parts = Vec::new();
    if days > 0 {
        parts.push(if days == 1 { "1 day".to_string() } else { format!("{days} days") });
    }
    if hours > 0 {
        parts.push(format!("{hours} h"));
    }
    if rest > 0 && days == 0 {
        parts.push(format!("{rest} min"));
    }
    if parts.is_empty() { "less than a minute".into() } else { parts.join(" ") }
}

pub fn auto_stop_seconds(value: &str) -> i64 {
    if value.is_empty() || value == "never" {
        return 0;
    }
    let mut total = 0;
    let mut number = String::new();
    for c in value.chars() {
        if c.is_ascii_digit() {
            number.push(c);
            continue;
        }
        let unit = match c {
            'd' => 86400,
            'h' => 3600,
            'm' => 60,
            's' => 1,
            _ => 0,
        };
        total += number.parse::<i64>().unwrap_or(0) * unit;
        number.clear();
    }
    total
}

pub fn auto_stop_label(value: &str) -> String {
    if value == "never" { "Never".into() } else { format!("After {} idle", human_auto_stop(auto_stop_seconds(value))) }
}

fn auto_stop_options(current: &str) -> Vec<(String, String)> {
    let mut values: Vec<String> = AUTO_STOP_PRESETS.iter().map(|v| v.to_string()).collect();
    if !current.is_empty() && !values.iter().any(|v| v == current) {
        values.push(current.to_string());
        values.sort_by_key(|v| if v == "never" { -1 } else { auto_stop_seconds(v) });
    }
    values.into_iter().map(|v| (v.clone(), auto_stop_label(&v))).collect()
}

fn starts_a_word(text: &str, query: &str) -> bool {
    let text = text.to_lowercase().split_whitespace().collect::<Vec<_>>().join(" ");
    text.starts_with(query) || text.contains(&format!(" {query}")) || text.contains(&format!("-{query}"))
}

fn normalized_query(query: &str) -> String {
    query.trim().to_lowercase().split_whitespace().collect::<Vec<_>>().join(" ")
}

fn setting_keywords(label: &str, pages: &[(String, String)]) -> String {
    SEARCHABLE
        .iter()
        .find(|(l, _)| *l == label)
        .map(|(_, words)| words.to_string())
        .or_else(|| pages.iter().find(|(title, _)| title == label).map(|(_, words)| words.clone()))
        .unwrap_or_default()
}

pub fn matching_settings(query: &str, labels: &[String], pages: &[(String, String)]) -> Option<Vec<String>> {
    let query = normalized_query(query);
    if query.is_empty() {
        return None;
    }
    let mut names: Vec<String> = labels.to_vec();
    let others = SEARCHABLE.iter().filter(|(l, _)| *l == "Password manager" || *l == "Apps").map(|(l, _)| l.to_string()).chain(pages.iter().map(|(title, _)| title.clone()));
    for other in others {
        if !names.contains(&other) {
            names.push(other);
        }
    }
    let (mut found, rest): (Vec<String>, Vec<String>) = names.into_iter().partition(|label| starts_a_word(label, &query) || starts_a_word(&setting_keywords(label, pages), &query));
    if query.len() >= 3 && "settings".starts_with(&query) {
        found.extend(rest);
    }
    Some(found)
}

pub fn best_setting(query: &str, found: &[String]) -> Option<String> {
    let query = normalized_query(query);
    let rank = |label: &str| {
        let words: Vec<String> = label.to_lowercase().split(|c: char| c.is_whitespace() || c == '-').map(str::to_string).collect();
        if label.to_lowercase() == query || words.iter().any(|w| *w == query) {
            0
        } else if starts_a_word(label, &query) {
            1
        } else {
            2
        }
    };
    found.iter().enumerate().min_by_key(|(i, label)| (rank(label), *i)).map(|(_, label)| label.clone())
}

fn task_failure(key: &str) -> &'static str {
    match key {
        "claude" => "Could not connect Claude",
        "claude-account" => "Could not change the Claude account",
        "github" => "Could not connect GitHub",
        "env" => "Could not save the variable",
        "tokens" => "Could not create the token",
        _ => "Could not save the setting",
    }
}

fn failed_confirm_title(question: &str) -> String {
    let asked = question.trim();
    let asked = asked.strip_suffix('?').unwrap_or(asked);
    let mut chars = asked.chars();
    match chars.next() {
        Some(first) => format!("Could not {}{}", first.to_lowercase(), chars.as_str()),
        None => "Could not do that".to_string(),
    }
}

fn valid_env_key(key: &str) -> bool {
    let mut chars = key.chars();
    chars.next().is_some_and(|c| c.is_ascii_alphabetic() || c == '_') && chars.all(|c| c.is_ascii_alphanumeric() || c == '_')
}

impl SettingsPage {
    pub fn new(workspace: WeakEntity<Workspace>, store: Entity<Store>, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = |cx: &mut Context<Self>, placeholder: &str| cx.new(|cx| TextInput::new(cx, placeholder.to_string()));
        let inputs = Inputs {
            git_name: input(cx, "Ada Lovelace"),
            git_email: input(cx, "ada@example.com"),
            env_key: input(cx, "KEY"),
            env_value: input(cx, "value"),
            token_name: input(cx, "Token name, e.g. laptop or ci"),
            claude_code: input(cx, "Authentication code"),
            claude_token: cx.new(|cx| TextInput::new(cx, "sk-ant-oat01-…").masked()),
            claude_label: input(cx, "Work, personal…"),
            settings_search: input(cx, "Search settings"),
            app_account: input(cx, "work"),
            app_key: cx.new(|cx| TextInput::new(cx, "Paste the key").masked()),
        };
        let mut subscriptions = Vec::new();
        let submit = |cx: &mut Context<Self>, window: &mut Window, entity: &Entity<TextInput>, action: fn(&mut Self, &mut Window, &mut Context<Self>)| {
            cx.subscribe_in(entity, window, move |this: &mut Self, _, event: &InputEvent, window, cx| match event {
                InputEvent::Submit => action(this, window, cx),
                InputEvent::Changed => cx.notify(),
                _ => {}
            })
        };
        subscriptions.push(submit(cx, window, &inputs.git_name, Self::save_git));
        subscriptions.push(submit(cx, window, &inputs.git_email, Self::save_git));
        subscriptions.push(submit(cx, window, &inputs.env_key, Self::add_env));
        subscriptions.push(submit(cx, window, &inputs.env_value, Self::add_env));
        subscriptions.push(cx.subscribe_in(&inputs.env_key, window, |this: &mut Self, entity, event: &InputEvent, _, cx| {
            if let InputEvent::Changed = event {
                let typed = entity.read(cx).text().trim().to_string();
                let found = this.env.iter().find(|v| v.key == typed).map(|v| (v.key.clone(), v.secret));
                if found.as_ref().map(|(key, _)| key) != this.env_match.as_ref() {
                    if let Some((_, secret)) = found {
                        this.env_secret = secret;
                    }
                    this.env_match = found.map(|(key, _)| key);
                    cx.notify();
                }
            }
        }));
        subscriptions.push(submit(cx, window, &inputs.token_name, Self::create_token));
        subscriptions.push(submit(cx, window, &inputs.claude_code, Self::finish_claude_login));
        subscriptions.push(submit(cx, window, &inputs.claude_token, Self::save_claude_token));
        subscriptions.push(submit(cx, window, &inputs.claude_label, Self::save_claude_label));
        subscriptions.push(submit(cx, window, &inputs.settings_search, Self::jump_to_best_setting));
        subscriptions.push(submit(cx, window, &inputs.app_account, Self::submit_app_account));
        subscriptions.push(submit(cx, window, &inputs.app_key, Self::submit_app_key));
        for entity in [inputs.claude_label.clone(), inputs.settings_search.clone(), inputs.app_account.clone(), inputs.app_key.clone()] {
            subscriptions.push(cx.subscribe_in(&entity, window, |this: &mut Self, entity, event: &InputEvent, window, cx| {
                if let InputEvent::Cancel = event {
                    if *entity == this.inputs.claude_label {
                        this.renaming = None;
                    } else if *entity == this.inputs.app_account || *entity == this.inputs.app_key {
                        this.apps.panel = None;
                    } else {
                        entity.update(cx, |input, cx| input.set_text("", cx));
                    }
                    window.blur(cx);
                    cx.notify();
                }
            }));
        }
        subscriptions.push(cx.subscribe_in(&store, window, |this: &mut Self, _, event: &StoreEvent, window, cx| {
            if matches!(event, StoreEvent::SettingsChanged) && this.tab == SettingsTab::General {
                this.reload_env_and_tokens(window, cx);
            }
        }));
        subscriptions.push(cx.observe_window_activation(window, |this, window, cx| {
            if window.is_window_active() && this.tab == SettingsTab::Apps {
                this.load_apps(window, cx);
            }
            if window.is_window_active() && this.tab == SettingsTab::General {
                this.reload_env_and_tokens(window, cx);
                if this.repos_error.is_some() && this.integrations.as_ref().is_some_and(|i| i.github.installed) {
                    this.load_repos(window, cx);
                }
            }
        }));
        let mut page = Self {
            workspace,
            store,
            tab: SettingsTab::General,
            me: None,
            integrations: None,
            accounts: None,
            accounts_error: None,
            env: Vec::new(),
            tokens: Vec::new(),
            env_failed: false,
            tokens_failed: false,
            repos: None,
            repos_error: None,
            busy: HashSet::new(),
            errors: HashMap::new(),
            confirm: None,
            menu: None,
            menu_closed: None,
            inputs,
            env_secret: true,
            env_match: None,
            token_expiry: String::new(),
            new_token: None,
            claude_add: ClaudeAdd::Closed,
            renaming: None,
            scroll: ScrollHandle::new(),
            section_count: 0,
            pending_section: None,
            failure_title: None,
            confirm_focus: cx.focus_handle(),
            menu_focus: cx.focus_handle(),
            now: crate::time::now(),
            logins: Default::default(),
            apps: Default::default(),
            _subscriptions: subscriptions,
        };
        page.reload(window, cx);
        page.start_clock(window, cx);
        page
    }

    fn start_clock(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        cx.spawn_in(window, async move |this, cx| {
            let mut ticks = 0u32;
            loop {
                cx.background_executor().timer(std::time::Duration::from_secs(15)).await;
                ticks += 1;
                let refresh = ticks % 4 == 0;
                let alive = this
                    .update_in(cx, |this, window, cx| {
                        this.now = crate::time::now();
                        if refresh && this.tab == SettingsTab::General && window.is_window_active() && this.integrations.as_ref().is_some_and(|i| i.claude.configured) {
                            this.load_claude_accounts(false, window, cx);
                        }
                        cx.notify();
                    })
                    .is_ok();
                if !alive {
                    return;
                }
            }
        })
        .detach();
    }

    pub fn push_subscription(&mut self, subscription: Subscription) {
        self._subscriptions.push(subscription);
    }

    pub fn client(&self, cx: &App) -> Option<Client> {
        self.store.read(cx).client.clone()
    }

    pub fn run<T: Send + 'static>(
        &mut self,
        key: Option<&str>,
        window: &mut Window,
        cx: &mut Context<Self>,
        work: impl FnOnce(&Client) -> ApiResult<T> + Send + 'static,
        done: impl FnOnce(&mut Self, T, &mut Window, &mut Context<Self>) + 'static,
    ) {
        let client = self.client(cx);
        let key = key.map(str::to_string);
        let failure_title = self.failure_title.take().unwrap_or_else(|| "Something went wrong".to_string());
        if let Some(key) = &key {
            self.busy.insert(key.clone());
            self.errors.remove(key);
        }
        cx.notify();
        let job = cx.background_executor().spawn(async move {
            match client {
                Some(client) => std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| work(&client))).unwrap_or_else(|_| Err(api_error("request failed"))),
                None => Err(api_error("Not signed in.")),
            }
        });
        cx.spawn_in(window, async move |this, cx| {
            let result = job.await;
            this.update_in(cx, |this, window, cx| {
                if let Some(key) = &key {
                    this.busy.remove(key);
                }
                match result {
                    Ok(value) => done(this, value, window, cx),
                    Err(error) => match &key {
                        Some(key) => {
                            this.errors.insert(key.clone(), api::failure_message(task_failure(key), &error));
                        }
                        None => this.toast_error(failure_title, error.message, cx),
                    },
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub fn toast(&self, title: impl Into<String>, detail: Option<String>, cx: &mut Context<Self>) {
        let title: String = title.into();
        self.store.update(cx, |store, cx| store.toast(title, detail, false, cx));
    }

    pub fn toast_error(&self, title: impl Into<String>, detail: String, cx: &mut Context<Self>) {
        let title: String = title.into();
        self.store.update(cx, |store, cx| store.toast(title, Some(detail), true, cx));
    }

    pub fn open_url(&self, url: &str, cx: &mut Context<Self>) {
        if url.starts_with('/') {
            let path = url.to_string();
            self.store.update(cx, |store, cx| store.open_dashboard(&path, cx));
        } else if !url.is_empty() {
            cx.open_url(url);
        }
    }

    pub fn command(&self, command: Command, window: &mut Window, cx: &mut Context<Self>) {
        self.workspace.update(cx, |workspace, cx| workspace.run(command, window, cx)).ok();
    }

    pub fn reload(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("load"),
            window,
            cx,
            |c| {
                Ok(std::thread::scope(|scope| {
                    let me = scope.spawn(|| fetch::<MyUser>(c, "/api/v1/me").ok());
                    let integrations = scope.spawn(|| fetch::<FullIntegrations>(c, "/api/v1/integrations"));
                    let env = scope.spawn(|| fetch::<Vec<EnvVar>>(c, "/api/v1/env").ok());
                    let tokens = scope.spawn(|| fetch::<Vec<ApiToken>>(c, "/api/v1/tokens").ok());
                    (me.join().ok().flatten(), integrations.join().unwrap_or_else(|_| Err(api_error("request failed"))), env.join().ok().flatten(), tokens.join().ok().flatten())
                }))
            },
            |this, (me, integrations, env, tokens), window, cx| {
                if me.is_some() {
                    this.me = me;
                }
                this.env_failed = env.is_none();
                this.tokens_failed = tokens.is_none();
                this.env = env.unwrap_or_default();
                this.tokens = tokens.unwrap_or_default();
                match integrations {
                    Ok(integrations) => {
                        let git = integrations.git.clone();
                        this.inputs.git_name.update(cx, |i, cx| i.set_text(git.name, cx));
                        this.inputs.git_email.update(cx, |i, cx| i.set_text(git.email, cx));
                        let installed = integrations.github.installed;
                        let claude = integrations.claude.configured;
                        this.integrations = Some(integrations);
                        if installed {
                            this.load_repos(window, cx);
                        }
                        if claude {
                            this.load_claude_accounts(false, window, cx);
                        }
                    }
                    Err(error) => {
                        this.errors.insert("load".into(), error.message);
                    }
                }
                this.update_placeholders(cx);
            },
        );
        if self.tab == SettingsTab::Passwords {
            self.load_logins(window, cx);
        }
        if self.tab == SettingsTab::Apps {
            self.load_apps(window, cx);
        }
    }

    fn reload_env_and_tokens(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.busy.contains("env") || self.busy.contains("tokens") || self.busy.contains("load") {
            return;
        }
        self.run(
            None,
            window,
            cx,
            |c| {
                Ok(std::thread::scope(|scope| {
                    let env = scope.spawn(|| fetch::<Vec<EnvVar>>(c, "/api/v1/env").ok());
                    let tokens = scope.spawn(|| fetch::<Vec<ApiToken>>(c, "/api/v1/tokens").ok());
                    (env.join().ok().flatten(), tokens.join().ok().flatten())
                }))
            },
            |this, (env, tokens), _, _| {
                if this.busy.contains("env") || this.busy.contains("tokens") {
                    return;
                }
                if let Some(env) = env {
                    this.env = env;
                    this.env_failed = false;
                }
                if let Some(tokens) = tokens {
                    this.tokens = tokens;
                    this.tokens_failed = false;
                }
            },
        );
    }

    fn update_placeholders(&mut self, cx: &mut Context<Self>) {
        let Some(me) = self.me.clone() else { return };
        let name = if me.login.is_empty() { "Ada Lovelace".to_string() } else { me.login.clone() };
        let email = if me.github_id > 0 { format!("{}+{}@users.noreply.github.com", me.github_id, me.login) } else { "ada@example.com".into() };
        self.inputs.git_name.update(cx, |i, cx| i.set_placeholder(name, cx));
        self.inputs.git_email.update(cx, |i, cx| i.set_placeholder(email, cx));
    }

    pub fn set_tab(&mut self, tab: SettingsTab, window: &mut Window, cx: &mut Context<Self>) {
        if self.tab != tab {
            self.inputs.settings_search.update(cx, |input, cx| input.set_text("", cx));
        }
        self.tab = tab;
        self.menu = None;
        match tab {
            SettingsTab::Passwords => self.load_logins(window, cx),
            SettingsTab::Apps => self.load_apps(window, cx),
            SettingsTab::General => {}
        }
        cx.notify();
    }

    fn page_keywords(&self, cx: &App) -> Vec<(String, String)> {
        self.store.read(cx).ext_pages.iter().map(|p| (p.title.clone(), p.keywords.join(" ").to_lowercase())).collect()
    }

    fn open_other_setting(&mut self, label: &str, window: &mut Window, cx: &mut Context<Self>) {
        match label {
            "Password manager" => self.set_tab(SettingsTab::Passwords, window, cx),
            "Apps" => self.set_tab(SettingsTab::Apps, window, cx),
            title => {
                if let Some(page_ref) = self.store.read(cx).ext_pages.iter().find(|p| p.title == title).cloned() {
                    self.workspace.update(cx, |workspace, cx| workspace.open_ext_page(page_ref, window, cx)).ok();
                }
            }
        }
    }

    fn jump_to_best_setting(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let query = self.inputs.settings_search.read(cx).text().to_string();
        let pages = self.page_keywords(cx);
        let mut labels: Vec<String> = vec!["Account".to_string()];
        labels.extend(self.store.read(cx).settings_links.iter().map(|l| l.label.clone()));
        labels.extend(SECTIONS.iter().skip(1).map(|(label, _)| label.to_string()));
        labels.push("This app".into());
        let Some(found) = matching_settings(&query, &labels, &pages) else { return };
        let current = match self.tab {
            SettingsTab::General => None,
            SettingsTab::Passwords => Some("Password manager"),
            SettingsTab::Apps => Some("Apps"),
        };
        let found: Vec<String> = found.into_iter().filter(|label| Some(label.as_str()) != current).collect();
        let Some(best) = best_setting(&query, &found) else { return };
        window.blur(cx);
        if current.is_some() && labels.contains(&best) {
            self.show_section(&best, window, cx);
        } else if labels.contains(&best) {
            self.pending_section = Some(best);
            cx.notify();
        } else {
            self.open_other_setting(&best, window, cx);
        }
    }

    pub fn show_section(&mut self, label: &str, window: &mut Window, cx: &mut Context<Self>) {
        match label {
            "Password manager" => self.set_tab(SettingsTab::Passwords, window, cx),
            "Apps" => self.set_tab(SettingsTab::Apps, window, cx),
            _ => {
                self.inputs.settings_search.update(cx, |input, cx| input.set_text("", cx));
                self.pending_section = Some(label.to_string());
                self.set_tab(SettingsTab::General, window, cx);
            }
        }
    }

    fn load_repos(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.repos_error = None;
        let client = self.client(cx);
        let job = cx.background_executor().spawn(async move { client.map(|c| fetch::<Vec<Repo>>(&c, "/api/v1/github/repos")) });
        cx.spawn_in(window, async move |this, cx| {
            let result = job.await;
            this.update(cx, |this, cx| {
                match result {
                    Some(Ok(repos)) => this.repos = Some(repos),
                    Some(Err(error)) if this.repos.is_none() => {
                        let failure = api::failure_message("Could not load your repositories", &error);
                        this.repos_error = Some(format!("{}. Press Refresh to try again.", failure.trim_end_matches('.')));
                    }
                    Some(Err(_)) => {}
                    None => {}
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub fn load_claude_accounts(&mut self, refresh: bool, window: &mut Window, cx: &mut Context<Self>) {
        let path = if refresh { "/api/v1/integrations/claude/accounts?refresh=1" } else { "/api/v1/integrations/claude/accounts" };
        let previous = self.accounts.as_ref().and_then(|a| a.iter().find(|a| a.active).map(|a| a.id.clone()));
        self.busy.insert(if refresh { "claude-usage" } else { "claude-usage-check" }.into());
        let client = self.client(cx);
        let job = cx.background_executor().spawn(async move { client.map(|c| fetch::<Vec<ClaudeAccount>>(&c, path)) });
        cx.spawn_in(window, async move |this, cx| {
            let result = job.await;
            this.update_in(cx, |this, window, cx| {
                this.busy.remove("claude-usage");
                this.busy.remove("claude-usage-check");
                match result {
                    Some(Ok(accounts)) => {
                        let active = accounts.iter().find(|a| a.active).map(|a| a.id.clone());
                        this.accounts = Some(accounts);
                        this.accounts_error = None;
                        this.now = crate::time::now();
                        if previous.is_some() && active != previous && this.auto_switch().enabled {
                            this.refresh_integrations(window, cx);
                        }
                    }
                    Some(Err(error)) => this.accounts_error = Some(error.message),
                    None => {}
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn refresh_integrations(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.run(None, window, cx, |c| fetch::<FullIntegrations>(c, "/api/v1/integrations"), |this, integrations, _, cx| {
            this.integrations = Some(integrations);
            this.store.update(cx, |store, cx| store.load_integrations(cx));
        });
    }

    pub fn auto_switch(&self) -> AutoSwitch {
        self.integrations.as_ref().and_then(|i| i.claude_auto_switch.clone()).unwrap_or_default()
    }

    fn merge_accounts(&mut self, next: Vec<ClaudeAccount>) {
        let usage: HashMap<String, Option<ClaudeUsage>> = self.accounts.iter().flatten().map(|a| (a.id.clone(), a.usage.clone())).collect();
        self.accounts = Some(
            next.into_iter()
                .map(|mut a| {
                    if a.usage.is_none() {
                        a.usage = usage.get(&a.id).cloned().flatten();
                    }
                    a
                })
                .collect(),
        );
    }

    fn change_account(&mut self, method: Method, path: String, body: Option<Value>, message: Option<String>, window: &mut Window, cx: &mut Context<Self>) {
        self.run(Some("claude-account"), window, cx, move |c| call::<Vec<ClaudeAccount>>(c, method, &path, body), move |this, accounts, window, cx| {
            this.merge_accounts(accounts);
            this.refresh_integrations(window, cx);
            if let Some(message) = message {
                this.toast(message, Some("Running Claude sessions switch on their next message.".into()), cx);
            }
        });
    }

    fn move_claude_account(&mut self, from: usize, to: usize, window: &mut Window, cx: &mut Context<Self>) {
        let Some(accounts) = self.accounts.as_mut() else { return };
        if from == to || to >= accounts.len() || from >= accounts.len() || self.busy.contains("claude-account") {
            return;
        }
        let account = accounts.remove(from);
        let path = format!("/api/v1/integrations/claude/accounts/{}", api::escape(&account.id));
        accounts.insert(to, account);
        let body = json!({ "position": to + 1 });
        self.busy.insert("claude-account".into());
        self.errors.remove("claude-account");
        cx.notify();
        let client = self.client(cx);
        let job = cx.background_executor().spawn(async move {
            match client {
                Some(client) => call::<Vec<ClaudeAccount>>(&client, Method::PATCH, &path, Some(body)),
                None => Err(api_error("Not signed in.")),
            }
        });
        cx.spawn_in(window, async move |this, cx| {
            let result = job.await;
            this.update_in(cx, |this, window, cx| {
                this.busy.remove("claude-account");
                match result {
                    Ok(accounts) => this.merge_accounts(accounts),
                    Err(error) => {
                        this.errors.insert("claude-account".into(), api::failure_message("Could not change the Claude account", &error));
                        this.load_claude_accounts(false, window, cx);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn set_auto_switch(&mut self, enabled: bool, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("claude-auto-switch"),
            window,
            cx,
            move |c| call::<AutoSwitch>(c, Method::PUT, "/api/v1/integrations/claude/auto-switch", Some(json!({ "enabled": enabled }))),
            move |this, saved, _, cx| {
                if let Some(integrations) = this.integrations.as_mut() {
                    integrations.claude_auto_switch = Some(saved);
                }
                this.toast(
                    if enabled { "Auto-switch is on" } else { "Auto-switch is off" },
                    Some(if enabled { "Sandboxes move to another account before the one in use runs out." } else { "Sandboxes stay on the account you choose." }.into()),
                    cx,
                );
            },
        );
    }

    fn start_claude_login(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.run(Some("claude"), window, cx, |c| call::<LoginStart>(c, Method::POST, "/api/v1/integrations/claude/login", Some(json!({}))), |this, start, window, cx| {
            cx.open_url(&start.url);
            this.inputs.claude_code.update(cx, |i, cx| i.set_text("", cx));
            this.claude_add = ClaudeAdd::Code(start.url, start.state);
            let focus = this.inputs.claude_code.read(cx).focus_handle(cx);
            focus.focus(window, cx);
        });
    }

    fn announce_claude(&mut self, result: ClaudeSignIn, window: &mut Window, cx: &mut Context<Self>) {
        let name = account_name(&result.label, &result.account, &result.hint);
        let active = self.integrations.as_ref().map(|i| i.claude.id.clone()).unwrap_or_default();
        if !result.id.is_empty() && result.id == active {
            self.toast("Claude Code signed in", Some(format!("As {name}. Running sandboxes are being updated.")), cx);
        } else {
            self.toast("Claude account added", Some(format!("{name} is ready. Press Use on it to switch sandboxes over.")), cx);
        }
        self.load_claude_accounts(false, window, cx);
    }

    fn after_claude_saved(&mut self, result: ClaudeSignIn, window: &mut Window, cx: &mut Context<Self>) {
        self.claude_add = ClaudeAdd::Closed;
        self.run(None, window, cx, |c| fetch::<FullIntegrations>(c, "/api/v1/integrations"), move |this, integrations, window, cx| {
            this.integrations = Some(integrations);
            this.store.update(cx, |store, cx| store.load_integrations(cx));
            this.announce_claude(result, window, cx);
        });
    }

    fn finish_claude_login(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let ClaudeAdd::Code(_, state) = self.claude_add.clone() else { return };
        let code = self.inputs.claude_code.read(cx).text().trim().to_string();
        if code.is_empty() {
            self.errors.insert("claude".into(), "Paste the code Claude shows.".into());
            cx.notify();
            return;
        }
        self.run(
            Some("claude"),
            window,
            cx,
            move |c| call::<ClaudeSignIn>(c, Method::POST, "/api/v1/integrations/claude/login/complete", Some(json!({ "code": code, "state": state }))),
            |this, result, window, cx| this.after_claude_saved(result, window, cx),
        );
    }

    fn save_claude_token(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let token = self.inputs.claude_token.read(cx).text().trim().to_string();
        if token.is_empty() {
            self.errors.insert("claude".into(), "Paste the token first.".into());
            cx.notify();
            return;
        }
        self.run(
            Some("claude"),
            window,
            cx,
            move |c| call::<ClaudeSignIn>(c, Method::PUT, "/api/v1/integrations/claude", Some(json!({ "token": token }))),
            |this, result, window, cx| {
                this.inputs.claude_token.update(cx, |i, cx| i.set_text("", cx));
                this.after_claude_saved(result, window, cx)
            },
        );
    }

    fn save_claude_label(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(id) = self.renaming.take() else { return };
        let label = self.inputs.claude_label.read(cx).text().trim().to_string();
        self.change_account(Method::PATCH, format!("/api/v1/integrations/claude/accounts/{}", api::escape(&id)), Some(json!({ "label": label })), None, window, cx);
    }

    fn sync_github(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.run(Some("github"), window, cx, |c| call::<GitHub>(c, Method::POST, "/api/v1/integrations/github/sync", Some(json!({}))), |this, github, window, cx| {
            let installed = github.installed;
            let installed_on = if github.accounts.is_empty() { github.account.clone() } else { crate::routines_page::join_words(&github.accounts) };
            let detail = (!installed_on.is_empty()).then(|| format!("Installed on {installed_on}."));
            if let Some(integrations) = this.integrations.as_mut() {
                integrations.github = github;
            }
            this.toast("GitHub refreshed", detail, cx);
            if installed {
                this.load_repos(window, cx);
            }
        });
    }

    fn set_timezone(&mut self, zone: String, window: &mut Window, cx: &mut Context<Self>) {
        let sent = zone.clone();
        self.run(Some("timezone"), window, cx, move |c| call::<Value>(c, Method::PUT, "/api/v1/me/timezone", Some(json!({ "timezone": sent }))), move |this, _, _, cx| {
            if let Some(me) = this.me.as_mut() {
                me.timezone = zone.clone();
            }
            this.toast("Time zone saved", Some(format!("Routines and times now use {zone}.")), cx);
            this.store.update(cx, |store, cx| store.load_settings(cx));
        });
    }

    fn set_session_model(&mut self, model: String, window: &mut Window, cx: &mut Context<Self>) {
        let body = json!({ "model": model, "subagentModel": "" });
        self.run(
            Some("session-model"),
            window,
            cx,
            move |c| call::<Value>(c, Method::PUT, "/api/v1/integrations/session-model", Some(body)),
            move |this, _, _, cx| {
                if let Some(integrations) = this.integrations.as_mut() {
                    integrations.session_model.model = model.clone();
                }
                this.toast("Session model saved", Some("New sessions will start with it.".into()), cx);
                this.store.update(cx, |store, cx| store.load_integrations(cx));
            },
        );
    }

    fn set_auto_stop(&mut self, value: String, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("auto-stop"),
            window,
            cx,
            move |c| call::<AutoStop>(c, Method::PUT, "/api/v1/integrations/auto-stop", Some(json!({ "autoStop": value }))),
            |this, saved, _, cx| {
                if let Some(integrations) = this.integrations.as_mut() {
                    integrations.auto_stop = Some(saved);
                }
                this.toast("Auto-stop saved", Some("Sandboxes without their own setting follow it.".into()), cx);
            },
        );
    }

    fn set_sandbox_access(&mut self, enabled: bool, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("sandbox-access"),
            window,
            cx,
            move |c| call::<Value>(c, Method::PUT, "/api/v1/integrations/sandbox-access", Some(json!({ "enabled": enabled }))),
            move |this, _, _, cx| {
                if let Some(integrations) = this.integrations.as_mut() {
                    integrations.sandbox_access.enabled = enabled;
                }
                this.toast(
                    if enabled { "Sandboxes can use ent" } else { "Sandbox access turned off" },
                    Some(if enabled { "Running sandboxes are being updated." } else { "Every sandbox token was revoked." }.into()),
                    cx,
                );
            },
        );
    }

    fn set_ai_search(&mut self, enabled: bool, window: &mut Window, cx: &mut Context<Self>) {
        self.run(
            Some("ai-search"),
            window,
            cx,
            move |c| call::<Value>(c, Method::PUT, "/api/v1/integrations/ai-search", Some(json!({ "enabled": enabled }))),
            move |this, _, _, cx| {
                if let Some(integrations) = this.integrations.as_mut() {
                    integrations.ai_search = Some(Enabled { enabled });
                }
                this.toast(if enabled { "Claude searches your sessions" } else { "Claude search turned off" }, None, cx);
            },
        );
    }

    fn save_git(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let name = self.inputs.git_name.read(cx).text().trim().to_string();
        let email = self.inputs.git_email.read(cx).text().trim().to_string();
        self.run(
            Some("git"),
            window,
            cx,
            move |c| call::<GitIdentity>(c, Method::PUT, "/api/v1/integrations/git", Some(json!({ "name": name, "email": email }))),
            |this, saved, _, cx| {
                if let Some(integrations) = this.integrations.as_mut() {
                    integrations.git = saved;
                }
                this.toast("Git identity saved", None, cx);
            },
        );
    }

    fn add_env(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let key = self.inputs.env_key.read(cx).text().trim().to_string();
        let value = self.inputs.env_value.read(cx).text().to_string();
        if key.is_empty() {
            self.errors.insert("env".into(), "Enter a key.".into());
            cx.notify();
            return;
        }
        if !valid_env_key(&key) {
            self.errors.insert("env".into(), "Letters, digits and _, not starting with a digit".into());
            cx.notify();
            return;
        }
        let replaced = self.env.iter().any(|v| v.key == key);
        let secret = self.env_secret;
        let sent = key.clone();
        self.run(
            Some("env"),
            window,
            cx,
            move |c| call::<Vec<EnvVar>>(c, Method::PUT, "/api/v1/env", Some(json!({ "vars": { sent: value }, "secret": secret }))),
            move |this, env, _, cx| {
                this.env = env;
                this.inputs.env_key.update(cx, |i, cx| i.set_text("", cx));
                this.inputs.env_value.update(cx, |i, cx| i.set_text("", cx));
                this.toast(if replaced { format!("Replaced the value of {key}") } else { format!("Saved {key}") }, None, cx);
                this.store.update(cx, |store, cx| store.load_settings(cx));
            },
        );
    }

    fn create_token(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let name = self.inputs.token_name.read(cx).text().trim().to_string();
        if name.is_empty() {
            self.errors.insert("tokens".into(), "Name the token first.".into());
            cx.notify();
            return;
        }
        let expires = self.token_expiry.clone();
        self.run(
            Some("tokens"),
            window,
            cx,
            move |c| call::<ApiToken>(c, Method::POST, "/api/v1/tokens", Some(json!({ "name": name, "expiresIn": expires }))),
            |this, created, _, cx| {
                let mut listed = created.clone();
                listed.token.clear();
                this.tokens.insert(0, listed);
                this.new_token = Some(created);
                this.inputs.token_name.update(cx, |i, cx| i.set_text("", cx));
                this.token_expiry.clear();
            },
        );
    }

    pub fn ask(&mut self, confirm: Confirm, window: &mut Window, cx: &mut Context<Self>) {
        self.confirm = Some(confirm);
        self.confirm_focus.focus(window, cx);
        cx.notify();
    }

    fn confirm_text(&self, confirm: &Confirm) -> (String, String, String, bool) {
        match confirm {
            Confirm::SignOut => ("Sign out?".into(), "You will need to sign in again to use ent in this app, and it stops getting notifications.".into(), "Sign out".into(), false),
            Confirm::SignOutEverywhere => (
                "Sign out everywhere?".into(),
                "Signs you out of every browser and app, this one included, turns off notifications on every device, and disconnects the CLI, scripts and connected apps such as Claude until you sign in again. Your sandboxes and Claude sessions keep running.".into(),
                "Sign out everywhere".into(),
                true,
            ),
            Confirm::RemoveClaude { name, body, .. } => (format!("Remove {name}?"), body.clone(), "Remove".into(), true),
            Confirm::DeleteEnv(key) => (format!("Delete {key}?"), "Running sandboxes drop it within seconds, in new terminals and Claude sessions. Programs that are already running keep it until they restart.".into(), "Delete variable".into(), true),
            Confirm::RevokeToken { name, connector: true, .. } => (format!("Disconnect “{name}”?"), format!("{name} can no longer use your ent account. To use it again, connect it again from {name}."), "Disconnect".into(), true),
            Confirm::RevokeToken { name, .. } => (format!("Revoke “{name}”?"), "Anything using this token stops working immediately.".into(), "Revoke token".into(), true),
            Confirm::DeleteLogin { site, forgets, .. } => (format!("Delete the {site} login?"), format!("{forgets} Sandboxes that are signed in stay signed in until the site signs them out."), "Delete login".into(), true),
            Confirm::RevokeLogin { site, sandbox, .. } => (
                format!("Stop {} using the {site} login?", self.sandbox_name(sandbox)),
                "Claude in that sandbox can no longer have ent type it. The sandbox itself is not touched, its Chrome stays signed in until you sign out in its desktop, and the login stays saved for your other sandboxes.".into(),
                "Revoke access".into(),
                true,
            ),
            Confirm::Disconnect { name, account, .. } => (format!("Disconnect {}?", crate::settings_apps::account_label(name, account)), "Claude in your sandboxes loses its tools, also in running sessions. You can connect it again any time.".into(), "Disconnect".into(), true),
            Confirm::UnlinkSlack { team_name, .. } => {
                let bot = self.apps.slack.as_ref().map(|s| s.bot_name.clone()).unwrap_or_else(|| "ent".into());
                ("Unlink your Slack account?".into(), format!("@{bot} no longer knows who you are in {team_name}, and Claude loses its Slack tools."), "Unlink".into(), true)
            }
        }
    }

    fn do_confirm(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(confirm) = self.confirm.take() else { return };
        self.failure_title = Some(failed_confirm_title(&self.confirm_text(&confirm).0));
        cx.notify();
        match confirm {
            Confirm::SignOut => self.command(Command::SignOut, window, cx),
            Confirm::SignOutEverywhere => self.run(None, window, cx, |c| call::<Value>(c, Method::POST, "/api/v1/auth/sign-out-everywhere", Some(json!({ "keepCurrent": false }))), |this, _, window, cx| this.command(Command::SignOut, window, cx)),
            Confirm::RemoveClaude { id, name, .. } => self.run(
                None,
                window,
                cx,
                move |c| call::<Vec<ClaudeAccount>>(c, Method::DELETE, &format!("/api/v1/integrations/claude/accounts/{}", api::escape(&id)), None),
                move |this, accounts, window, cx| {
                    this.merge_accounts(accounts);
                    this.refresh_integrations(window, cx);
                    this.toast(format!("Removed {name}"), None, cx);
                },
            ),
            Confirm::DeleteEnv(key) => {
                let path = format!("/api/v1/env/{}", api::escape(&key));
                self.run(None, window, cx, move |c| c.delete(&path), move |this, _, _, cx| {
                    this.env.retain(|v| v.key != key);
                    this.toast(format!("Deleted {key}"), None, cx);
                    this.store.update(cx, |store, cx| store.load_settings(cx));
                })
            }
            Confirm::RevokeToken { id, name, .. } => {
                let path = format!("/api/v1/tokens/{}", api::escape(&id));
                self.run(
                    None,
                    window,
                    cx,
                    move |c| match c.delete(&path) {
                        Err(e) if e.status == 404 => Ok(()),
                        other => other,
                    },
                    move |this, _, _, cx| {
                        this.tokens.retain(|t| t.id != id);
                        if this.new_token.as_ref().is_some_and(|t| t.id == id) {
                            this.new_token = None;
                        }
                        this.toast(format!("Revoked {name}"), None, cx);
                    },
                )
            }
            Confirm::DeleteLogin { id, site, .. } => self.delete_login(id, site, window, cx),
            Confirm::RevokeLogin { id, sandbox, .. } => self.revoke_login(id, sandbox, window, cx),
            Confirm::Disconnect { app, name, account } => self.disconnect_app(app, name, account, window, cx),
            Confirm::UnlinkSlack { team, user, .. } => self.unlink_slack(team, user, window, cx),
        }
        self.failure_title = None;
    }

    pub fn open_menu(&mut self, pick: Pick, options: Vec<(String, String)>, selected: String, filterable: bool, window: &mut Window, cx: &mut Context<Self>) {
        if self.menu_closed.take().is_some_and(|closed| closed == pick) {
            return;
        }
        if self.menu.as_ref().is_some_and(|m| m.pick == pick) {
            self.menu = None;
            cx.notify();
            return;
        }
        let highlight = options.iter().position(|o| o.0 == selected).unwrap_or(0);
        let filter = filterable.then(|| {
            let input = cx.new(|cx| TextInput::new(cx, "Search"));
            self._subscriptions.push(cx.subscribe_in(&input, window, |this: &mut Self, _, event: &InputEvent, window, cx| match event {
                InputEvent::Changed => {
                    if let Some(menu) = this.menu.as_mut() {
                        menu.highlight = 0;
                    }
                    cx.notify();
                }
                InputEvent::Submit => this.pick_highlighted(window, cx),
                InputEvent::Cancel => this.close_menu(window, cx),
                InputEvent::Down => this.move_highlight(1, cx),
                InputEvent::Up => this.move_highlight(-1, cx),
                _ => {}
            }));
            input
        });
        match &filter {
            Some(input) => {
                let focus = input.read(cx).focus_handle(cx);
                focus.focus(window, cx);
            }
            None => self.menu_focus.focus(window, cx),
        }
        self.menu = Some(Menu { pick, options, selected, filter, highlight });
        cx.notify();
    }

    fn close_menu(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.menu = None;
        window.blur(cx);
        cx.notify();
    }

    fn shown_options(&self, cx: &App) -> Vec<(String, String)> {
        let Some(menu) = &self.menu else { return Vec::new() };
        let needle = menu.filter.as_ref().map(|f| f.read(cx).text().trim().to_lowercase()).unwrap_or_default();
        menu.options.iter().filter(|(value, label)| needle.is_empty() || label.to_lowercase().contains(&needle) || value.to_lowercase().replace('_', " ").contains(&needle)).cloned().collect()
    }

    fn move_highlight(&mut self, delta: isize, cx: &mut Context<Self>) {
        let count = self.shown_options(cx).len() as isize;
        if let Some(menu) = self.menu.as_mut().filter(|_| count > 0) {
            menu.highlight = ((menu.highlight as isize + delta).rem_euclid(count)) as usize;
            cx.notify();
        }
    }

    fn pick_highlighted(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let shown = self.shown_options(cx);
        let Some(menu) = self.menu.as_ref() else { return };
        if let Some((value, _)) = shown.get(menu.highlight.min(shown.len().saturating_sub(1))).cloned() {
            let pick = menu.pick.clone();
            self.choose(pick, value, window, cx);
        }
    }

    fn choose(&mut self, pick: Pick, value: String, window: &mut Window, cx: &mut Context<Self>) {
        self.menu = None;
        window.blur(cx);
        cx.notify();
        match pick {
            Pick::SessionModel => self.set_session_model(value, window, cx),
            Pick::AutoStop => self.set_auto_stop(value, window, cx),
            Pick::Timezone => self.set_timezone(value, window, cx),
            Pick::TokenExpiry => self.token_expiry = value,
            Pick::Grant => self.logins.grant = value,
            Pick::SlackDefault(team, user) => self.set_slack_default(team, user, value, window, cx),
        }
    }

    pub fn select(&self, pick: Pick, text: String, options: Vec<(String, String)>, selected: String, filterable: bool, disabled: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let open = self.menu.as_ref().is_some_and(|m| m.pick == pick);
        let id = SharedString::from(format!("select-{}", pick_key(&pick)));
        let menu = open.then(|| self.render_menu(&theme, cx));
        let trigger_pick = pick.clone();
        div()
            .flex_none()
            .flex()
            .flex_col()
            .child(sui::select_trigger(id, text, open, disabled, &theme).when(!disabled, |d| {
                d.on_click(cx.listener(move |this, _, window, cx| this.open_menu(trigger_pick.clone(), options.clone(), selected.clone(), filterable, window, cx)))
            }))
            .children(menu)
            .into_any_element()
    }

    fn render_menu(&self, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let menu = self.menu.as_ref().expect("menu");
        let shown = self.shown_options(cx);
        let highlight = menu.highlight.min(shown.len().saturating_sub(1));
        let pick = menu.pick.clone();
        let filter = menu.filter.clone();
        let list = div()
            .id("settings-menu")
            .occlude()
            .min_w(px(220.))
            .max_w(px(360.))
            .mt_1()
            .rounded(px(10.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_lg()
            .p_1()
            .flex()
            .flex_col()
            .track_focus(&self.menu_focus)
            .on_key_down(cx.listener(|this, event: &KeyDownEvent, window, cx| match event.keystroke.key.as_str() {
                "escape" => this.close_menu(window, cx),
                "down" => this.move_highlight(1, cx),
                "up" => this.move_highlight(-1, cx),
                "enter" => this.pick_highlighted(window, cx),
                _ => {}
            }))
            .on_mouse_down_out(cx.listener(|this, _, _, cx| {
                if let Some(menu) = this.menu.take() {
                    this.menu_closed = Some(menu.pick);
                    let pick_cleared = cx.entity().downgrade();
                    cx.defer(move |cx| {
                        pick_cleared.update(cx, |this, cx| {
                            this.menu_closed = None;
                            cx.notify();
                        }).ok();
                    });
                }
                cx.notify();
            }))
            .when_some(filter, |d, input| d.child(div().p_1().child(sui::field(&input, true, false, theme))))
            .child(
                div()
                    .id("settings-menu-items")
                    .max_h(px(300.))
                    .overflow_y_scroll()
                    .flex()
                    .flex_col()
                    .when(shown.is_empty(), |d| d.child(div().px_2().py_1p5().text_size(px(12.5)).text_color(theme.faint).child("No matches")))
                    .children(shown.into_iter().enumerate().map(|(i, (value, label))| {
                        let selected = value == menu.selected;
                        let pick = pick.clone();
                        let hover = theme.hover;
                        div()
                            .id(("settings-menu-item", i))
                            .px_2()
                            .h(px(28.))
                            .flex_none()
                            .flex()
                            .items_center()
                            .gap_2()
                            .rounded(px(6.))
                            .cursor_pointer()
                            .text_size(px(12.5))
                            .text_color(theme.text)
                            .when(i == highlight, |d| d.bg(theme.selected))
                            .hover(move |s| s.bg(hover))
                            .child(div().w(px(14.)).child(if selected { glyph(Glyph::Check, 13., theme.text).into_any_element() } else { div().into_any_element() }))
                            .child(div().flex_1().min_w_0().truncate().child(label))
                            .on_click(cx.listener(move |this, _, window, cx| this.choose(pick.clone(), value.clone(), window, cx)))
                    })),
            );
        deferred(anchored().snap_to_window_with_margin(px(8.)).child(list)).with_priority(2).into_any_element()
    }

    fn render_confirm(&self, window: &mut Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        let confirm = self.confirm.as_ref()?;
        let theme = *cx.theme();
        let (title, body, label, danger) = self.confirm_text(confirm);
        let size = window.viewport_size();
        let card = div()
            .id("settings-confirm")
            .occlude()
            .w(px(460.))
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_2xl()
            .p_5()
            .flex()
            .flex_col()
            .gap_4()
            .track_focus(&self.confirm_focus)
            .on_key_down(cx.listener(|this, event: &KeyDownEvent, window, cx| match event.keystroke.key.as_str() {
                "enter" if !event.is_held => this.do_confirm(window, cx),
                "escape" => {
                    this.confirm = None;
                    cx.notify();
                }
                _ => {}
            }))
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1p5()
                    .child(div().text_size(px(15.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(title))
                    .child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(body)),
            )
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0())
                    .child(btn("settings-confirm-cancel", "Cancel").on_click(cx.listener(|this, _, _, cx| {
                        this.confirm = None;
                        cx.notify();
                    })))
                    .child({
                        let confirm_button = btn("settings-confirm-ok", label).primary();
                        let confirm_button = if danger { confirm_button.danger() } else { confirm_button };
                        confirm_button.on_click(cx.listener(|this, _, window, cx| this.do_confirm(window, cx)))
                    }),
            );
        Some(overlay("settings-confirm-overlay", size, &theme, cx.listener(|this, _, _, cx| {
            this.confirm = None;
            cx.notify();
        }), card.into_any_element()))
    }

    fn tabs(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let pages = self.store.read(cx).ext_pages.clone();
        let tab = |id: &'static str, label: SharedString, which: Glyph, current: bool| {
            let hover = theme.text;
            div()
                .id(id)
                .h(px(34.))
                .px_1()
                .flex()
                .items_center()
                .gap_1p5()
                .border_b_2()
                .border_color(if current { theme.text } else { gpui::transparent_black() })
                .text_size(px(13.))
                .font_weight(FontWeight::MEDIUM)
                .text_color(if current { theme.text } else { theme.muted })
                .cursor_pointer()
                .hover(move |s| s.text_color(hover))
                .child(glyph(which, 15., if current { theme.text } else { theme.muted }))
                .child(label)
        };
        div()
            .flex()
            .gap_5()
            .border_b_1()
            .border_color(theme.border)
            .child(tab("settings-tab-general", "General".into(), Glyph::Settings, self.tab == SettingsTab::General).on_click(cx.listener(|this, _, window, cx| this.set_tab(SettingsTab::General, window, cx))))
            .child(tab("settings-tab-passwords", "Password manager".into(), Glyph::Key, self.tab == SettingsTab::Passwords).on_click(cx.listener(|this, _, window, cx| this.set_tab(SettingsTab::Passwords, window, cx))))
            .child(tab("settings-tab-apps", "Apps".into(), Glyph::Plug, self.tab == SettingsTab::Apps).on_click(cx.listener(|this, _, window, cx| this.set_tab(SettingsTab::Apps, window, cx))))
            .children(pages.into_iter().enumerate().map(|(i, page_ref)| {
                let title: SharedString = page_ref.title.clone().into();
                let workspace = self.workspace.clone();
                div()
                    .id(("settings-tab-page", i))
                    .h(px(34.))
                    .px_1()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .border_b_2()
                    .border_color(gpui::transparent_black())
                    .text_size(px(13.))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(theme.muted)
                    .cursor_pointer()
                    .child(glyph(Glyph::FileText, 15., theme.muted))
                    .child(title)
                    .on_click(move |_, window, cx| {
                        workspace.update(cx, |workspace, cx| workspace.open_ext_page(page_ref.clone(), window, cx)).ok();
                    })
            }))
            .into_any_element()
    }

    fn current_section(&self) -> usize {
        let count = self.section_count;
        if count == 0 {
            return 0;
        }
        let viewport = self.scroll.bounds();
        let offset = self.scroll.offset();
        let max = self.scroll.max_offset();
        if offset.y < px(0.) && -offset.y >= max.y - px(2.) {
            return count - 1;
        }
        let line = viewport.top() + px(32.);
        let mut current = 0;
        for i in 0..count {
            if let Some(bounds) = self.scroll.bounds_for_item(i) {
                if bounds.top() + offset.y <= line {
                    current = i;
                }
            }
        }
        current
    }

    fn nav(&self, labels: &[(String, Glyph)], pinned: Option<usize>, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let current = pinned.unwrap_or_else(|| self.current_section());
        div()
            .w(px(184.))
            .flex_none()
            .flex()
            .flex_col()
            .gap_0p5()
            .children(labels.iter().cloned().enumerate().map(|(i, (label, which))| {
                let selected = i == current;
                let hover = theme.hover;
                div()
                    .id(("settings-nav", i))
                    .h(px(30.))
                    .px_2p5()
                    .flex()
                    .items_center()
                    .gap_2()
                    .rounded(px(7.))
                    .text_size(px(13.))
                    .cursor_pointer()
                    .text_color(if selected { theme.text } else { theme.muted })
                    .when(selected, |d| d.bg(theme.selected))
                    .when(!selected, |d| d.hover(move |s| s.bg(hover)))
                    .child(glyph(which, 14., if selected { theme.text } else { theme.muted }))
                    .child(div().truncate().child(label))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.pending_section = None;
                        this.scroll.scroll_to_top_of_item(i);
                        cx.notify();
                    }))
            }))
            .into_any_element()
    }

    fn busy(&self, key: &str) -> bool {
        self.busy.contains(key)
    }

    fn error(&self, key: &str, theme: &Theme) -> Option<AnyElement> {
        sui::error_text(self.errors.get(key), theme)
    }

    fn render_general(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let links = self.store.read(cx).settings_links.clone();
        let mut labels: Vec<(String, Glyph)> = Vec::new();
        let mut cards: Vec<AnyElement> = Vec::new();
        labels.push(("Account".into(), Glyph::User));
        cards.push(self.account_card(cx));
        for (i, link) in links.into_iter().enumerate() {
            labels.push((link.label.clone(), Glyph::External));
            let href = link.href.clone();
            cards.push(
                card(("settings-link-card", i), &theme)
                    .child(card_body().child(head(
                        Some(logo_box(Glyph::External, &theme).into_any_element()),
                        link.label.clone(),
                        Vec::new(),
                        (!link.description.is_empty()).then(|| link.description.clone().into()),
                        vec![btn(("settings-link-open", i), format!("Open {}", link.label.to_lowercase())).primary().glyph(Glyph::External).on_click(move |_, _, cx| cx.open_url(&href)).into_any_element()],
                        &theme,
                    )))
                    .into_any_element(),
            );
        }
        for (label, which) in SECTIONS.iter().skip(1) {
            labels.push((label.to_string(), *which));
        }
        labels.push(("This app".into(), Glyph::Monitor));
        if self.integrations.is_none() {
            let message = self.errors.get("load").cloned();
            cards.push(
                card("settings-loading", &theme)
                    .child(card_body().child(match message {
                        Some(message) => div().flex().items_center().gap_3().child(div().flex_1().min_w_0().text_size(px(13.)).text_color(theme.danger).child(message)).child(btn("settings-retry", "Try again").small().on_click(cx.listener(|this, _, window, cx| this.reload(window, cx)))).into_any_element(),
                        None => div().text_size(px(13.)).text_color(theme.faint).child("Loading…").into_any_element(),
                    }))
                    .into_any_element(),
            );
            labels.truncate(cards.len());
        } else {
            cards.push(self.github_card(cx));
            cards.push(self.claude_card(window, cx));
            cards.push(self.timezone_card(cx));
            cards.push(self.notifications_card(cx));
            cards.push(self.session_model_card(cx));
            cards.push(self.auto_stop_card(cx));
            cards.push(self.sandbox_access_card(cx));
            cards.push(self.ai_search_card(cx));
            cards.push(self.git_card(window, cx));
            cards.push(self.env_card(window, cx));
            cards.push(self.tokens_card(window, cx));
            cards.push(self.this_app_card(cx));
        }
        let query = self.inputs.settings_search.read(cx).text().to_string();
        let pages = self.page_keywords(cx);
        let mut elsewhere: Vec<String> = Vec::new();
        if let Some(found) = matching_settings(&query, &labels.iter().map(|(label, _)| label.clone()).collect::<Vec<_>>(), &pages) {
            let mut kept_labels = Vec::new();
            let mut kept_cards = Vec::new();
            for (i, card) in cards.into_iter().enumerate() {
                if found.contains(&labels[i].0) {
                    kept_labels.push(labels[i].clone());
                    kept_cards.push(card);
                }
            }
            elsewhere = found.iter().filter(|f| !labels.iter().any(|(label, _)| label == *f)).cloned().collect();
            if kept_cards.is_empty() && elsewhere.is_empty() {
                let text = format!("No settings match “{}”", query.trim());
                kept_cards.push(card("settings-no-match", &theme).child(card_body().child(div().text_size(px(13.)).text_color(theme.faint).child(text))).into_any_element());
            }
            labels = kept_labels;
            cards = kept_cards;
        }
        let also_in = (!elsewhere.is_empty()).then(|| {
            div().pb_3().flex().flex_wrap().items_center().gap_2().text_size(px(13.)).text_color(theme.muted).child("Also in").children(elsewhere.into_iter().map(|other| {
                let id = SharedString::from(format!("settings-also-{other}"));
                let label = other.clone();
                btn(id, label).small().on_click(cx.listener(move |this, _, window, cx| this.open_other_setting(&other, window, cx))).into_any_element()
            }))
        });
        self.section_count = cards.len();
        let pinned = self.pending_section.as_ref().and_then(|wanted| labels.iter().position(|(label, _)| label == wanted)).filter(|i| *i < cards.len());
        if let Some(index) = pinned {
            self.scroll.scroll_to_top_of_item(index);
        }
        let nav = self.nav(&labels, pinned, cx);
        div()
            .flex_1().min_w_0()
            .min_h_0()
            .flex()
            .gap_6()
            .child(div().pt_1().child(nav))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .h_full()
                    .max_w(px(780.))
                    .flex()
                    .flex_col()
                    .children(also_in)
                    .child(
                        div()
                            .id("settings-scroll")
                            .flex_1()
                            .min_h_0()
                            .min_w_0()
                            .overflow_y_scroll()
                            .track_scroll(&self.scroll)
                            .on_scroll(cx.listener(|this, _, _, cx| {
                                this.pending_section = None;
                                cx.notify();
                            }))
                            .pb(px(240.))
                            .pr_2()
                            .flex()
                            .flex_col()
                            .gap_5()
                            .children(cards),
                    ),
            )
            .into_any_element()
    }

    fn account_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let me = self.me.clone().unwrap_or_default();
        let fallback = self.store.read(cx).me.clone().unwrap_or_default();
        let login = if me.login.is_empty() { fallback.login.clone() } else { me.login.clone() };
        let admin = if me.id.is_empty() { fallback.admin } else { me.admin };
        let text = if admin {
            "You manage this server: its workers, the GitHub App and who may sign in. Your own sandboxes have no quota."
        } else if me.quota.any() {
            "You sign in with GitHub. Your sandboxes may use at most this much CPU, memory and disk together."
        } else {
            "You sign in with GitHub."
        };
        let initial = login.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_default();
        let avatar = div().flex_none().size(px(40.)).rounded_full().bg(theme.selected).flex().items_center().justify_center().text_size(px(16.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(initial);
        let mut body = card_body().child(head(
            Some(avatar.into_any_element()),
            if login.is_empty() { "Admin".to_string() } else { login },
            vec![if admin { badge("Admin", Tone::Success, &theme) } else { badge("Member", Tone::Plain, &theme) }.into_any_element()],
            Some(text.into()),
            vec![btn("settings-sign-out", "Sign out").small().ghost().on_click(cx.listener(|this, _, window, cx| this.ask(Confirm::SignOut, window, cx))).into_any_element()],
            &theme,
        ));
        if !admin && me.quota.any() {
            let gb = |mb: u32| {
                let gb = mb as f64 / 1024.;
                if gb.fract() == 0. { format!("{gb:.0} GB") } else { format!("{gb:.1} GB") }
            };
            let text = |used: String, limit: u32, format: String| if limit == 0 { format!("{used} · no limit") } else { format!("{used} / {format}") };
            body = body.child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_5()
                    .child(sui::meter("vCPU", pct(me.usage.cpus, me.quota.cpus), text(me.usage.cpus.to_string(), me.quota.cpus, format!("{} vCPU", me.quota.cpus)), &theme))
                    .child(sui::meter("Memory", pct(me.usage.memory_mb, me.quota.memory_mb), text(if me.usage.memory_mb == 0 { "0".into() } else { gb(me.usage.memory_mb) }, me.quota.memory_mb, gb(me.quota.memory_mb)), &theme))
                    .child(sui::meter("Disk", pct(me.usage.disk_gb, me.quota.disk_gb), text(if me.usage.disk_gb == 0 { "0".into() } else { format!("{} GB", me.usage.disk_gb) }, me.quota.disk_gb, format!("{} GB", me.quota.disk_gb)), &theme)),
            );
        }
        card("settings-account", &theme).child(body).into_any_element()
    }

    fn github_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let github = self.integrations.as_ref().map(|i| i.github.clone()).unwrap_or_default();
        let admin = self.me.as_ref().is_some_and(|m| m.admin);
        let status = if github.installed {
            badge("Connected", Tone::Success, &theme)
        } else if github.configured {
            badge(if admin { "App created, not installed" } else { "Not installed" }, Tone::Warn, &theme)
        } else {
            badge("Not connected", Tone::Plain, &theme)
        };
        let mut body = card_body().child(head(
            Some(logo_box(Glyph::GitHub, &theme).into_any_element()),
            "GitHub",
            vec![status.into_any_element()],
            Some(if admin {
                "This server has one GitHub App, used for sign-in and for repository access. Install it on your account or your organizations, and your sandboxes get short-lived tokens to clone, push and open pull requests on repositories you can push to, and nothing else."
            } else {
                "Install the ent GitHub App on your account or organizations and your sandboxes can clone, push and open pull requests on the repositories you pick, and nothing else."
            }
            .into()),
            Vec::new(),
            &theme,
        ));
        if !github.configured {
            body = body.child(sui::callout(Glyph::Info, Tone::Plain, div().child("The admin of this server has not set up the GitHub App yet."), &theme));
        }
        if github.configured && github.sign_in_needed {
            body = body.child(sui::callout(
                Glyph::Alert,
                Tone::Warn,
                div()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .child("Sign in with GitHub again so ent can see which repositories your sandboxes may use.")
                    .child(div().flex().child(btn("github-sign-in", "Sign in with GitHub").small().glyph(Glyph::GitHub).on_click(cx.listener(|this, _, _, cx| this.open_url("/auth/github?next=%2Fsettings%23github", cx))))),
                &theme,
            ));
        }
        if github.configured && !github.installed {
            let url = github.install_url.clone();
            body = body.child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_2()
                    .child(btn("github-install", "Install on your account").primary().glyph(Glyph::Plug).on_click(cx.listener(move |this, _, _, cx| this.open_url(&url, cx))))
                    .child(btn("github-installed", "I installed it, refresh").glyph(Glyph::Restart).busy(self.busy("github")).on_click(cx.listener(|this, _, window, cx| this.sync_github(window, cx)))),
            );
        }
        if github.installed {
            let accounts = if github.accounts.is_empty() { vec![github.account.clone()] } else { github.accounts.clone() };
            let key = |text: &'static str| div().w(px(110.)).flex_none().text_size(px(12.5)).text_color(theme.muted).child(text);
            let app_url = github.app_url.clone();
            let repos: AnyElement = match (&self.repos_error, &self.repos) {
                (Some(error), _) => div().text_size(px(12.5)).text_color(theme.faint).child(error.clone()).into_any_element(),
                (None, None) => div().w(px(220.)).h(px(16.)).rounded(px(4.)).bg(theme.field).into_any_element(),
                (None, Some(repos)) if repos.is_empty() => div().text_size(px(12.5)).text_color(theme.faint).child("None granted yet").into_any_element(),
                (None, Some(repos)) => div()
                    .flex()
                    .flex_wrap()
                    .gap_1p5()
                    .children(repos.iter().take(12).enumerate().map(|(i, repo)| {
                        let url = format!("https://github.com/{}", repo.full_name);
                        sui::mono_chip(("github-repo", i), if repo.private { Glyph::Lock } else { Glyph::GitHub }, repo.full_name.clone(), &theme).on_click(move |_, _, cx| cx.open_url(&url))
                    }))
                    .when(repos.len() > 12, |d| d.child(div().h(px(24.)).px_2().flex().items_center().rounded(px(6.)).bg(theme.field).border_1().border_color(theme.border).text_size(px(12.)).text_color(theme.muted).child(format!("+{} more", repos.len() - 12))))
                    .into_any_element(),
            };
            body = body.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_2p5()
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .child(key(if accounts.len() > 1 { "Accounts" } else { "Account" }))
                            .child(div().flex().flex_wrap().gap_3().text_size(px(13.)).children(accounts.into_iter().enumerate().map(|(i, account)| {
                                let url = format!("https://github.com/{account}");
                                sui::link_text(("github-account", i), account, &theme).on_click(move |_, _, cx| cx.open_url(&url))
                            }))),
                    )
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .child(key("App"))
                            .child(sui::link_text("github-app", github.app_slug.clone(), &theme).font_family(MONO_FONT).text_size(px(12.)).on_click(move |_, _, cx| {
                                if !app_url.is_empty() {
                                    cx.open_url(&app_url)
                                }
                            })),
                    )
                    .child(div().flex().flex_col().gap_1p5().child(key("Repositories")).child(repos)),
            );
            if github.private {
                let owner = if github.owner.is_empty() { "its owner".to_string() } else { github.owner.clone() };
                body = body.child(sui::callout(
                    Glyph::Alert,
                    Tone::Warn,
                    div().child(if admin {
                        format!("The GitHub App is private, so GitHub only lets {owner} install it, and other people cannot sign in or add their accounts. Make it public under Advanced in the app settings, then press Refresh.")
                    } else {
                        format!("The GitHub App is private, so only {owner} can install it. Ask the admin to make it public.")
                    }),
                    &theme,
                ));
            }
            if !github.app_missing_permissions.is_empty() {
                let missing = github.app_missing_permissions.join(", ");
                let text = if admin {
                    format!("The GitHub App lacks permissions ent uses: {missing}. Without repository administration, Claude cannot create repositories with gh repo create. Add them under Permissions in the app settings and save; everyone who installed the app then accepts them on GitHub.")
                } else if github.app_missing_permissions.iter().any(|p| p.starts_with("administration")) {
                    "Claude cannot create new GitHub repositories from your sandboxes yet: the GitHub App of this server lacks repository administration. Ask the admin of this server to add it. Existing repositories work as usual.".to_string()
                } else {
                    format!("The GitHub App of this server lacks permissions ent uses ({missing}), so some GitHub actions fail in your sandboxes. Ask the admin of this server to add them.")
                };
                let url = github.permissions_url.clone();
                body = body.child(sui::callout(
                    Glyph::Alert,
                    Tone::Warn,
                    div().flex().flex_col().gap_2().child(text).when(admin && !url.is_empty(), |d| {
                        d.child(div().flex().child(btn("github-permissions", "Edit app permissions").small().glyph(Glyph::External).on_click(move |_, _, cx| cx.open_url(&url))))
                    }),
                    &theme,
                ));
            }
            for (i, pending) in github.pending_permissions.iter().enumerate() {
                let who = if pending.account == github.account { "you accept".to_string() } else { format!("an owner of {} accepts", pending.account) };
                let url = pending.url.clone();
                body = body.child(sui::callout(
                    Glyph::Alert,
                    Tone::Warn,
                    div()
                        .flex()
                        .flex_col()
                        .gap_2()
                        .child(format!(
                            "The GitHub App asks for new permissions on {}: {}. Until {who} them, sandboxes cannot use them, for example to create repositories. Open the installation, press Review request, then Accept new permissions.",
                            pending.account,
                            pending.permissions.join(", ")
                        ))
                        .child(div().flex().child(btn(("github-pending", i), "Review permissions on GitHub").small().glyph(Glyph::External).on_click(move |_, _, cx| cx.open_url(&url)))),
                    &theme,
                ));
            }
            let (manage, add) = (github.install_url.clone(), github.install_url.clone());
            body = body.child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_2()
                    .child(btn("github-manage", "Manage repositories").glyph(Glyph::External).on_click(move |_, _, cx| cx.open_url(&manage)))
                    .when(!github.private, |d| d.child(btn("github-add-org", "Add organization").glyph(Glyph::Plus).tooltip("Install the app on an organization so sandboxes can clone its repositories").on_click(move |_, _, cx| cx.open_url(&add))))
                    .child(btn("github-refresh", "Refresh").glyph(Glyph::Restart).busy(self.busy("github")).on_click(cx.listener(|this, _, window, cx| this.sync_github(window, cx)))),
            );
        }
        body = body.children(self.error("github", &theme));
        card("settings-github", &theme).child(body).into_any_element()
    }

    fn claude_card(&self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let claude = self.integrations.as_ref().map(|i| i.claude.clone()).unwrap_or_default();
        let count = self.accounts.as_ref().map(|a| a.len()).unwrap_or(if claude.configured { 1 } else { 0 });
        let signed_out = self.accounts.as_ref().is_some_and(|a| !a.is_empty() && a.iter().all(|a| a.usage.as_ref().is_some_and(|u| u.status == "unauthorized")));
        let status = if claude.configured && signed_out {
            badge("Sign in again", Tone::Warn, &theme)
        } else if claude.configured {
            badge(if count > 1 { format!("{count} accounts") } else { "Signed in".into() }, Tone::Success, &theme)
        } else {
            badge("Not signed in", Tone::Plain, &theme)
        };
        let mut body = card_body().child(head(
            Some(logo_box(Glyph::Asterisk, &theme).into_any_element()),
            "Claude Code",
            vec![status.into_any_element()],
            Some("Sandboxes use one subscription at a time. Add more to switch when one runs low.".into()),
            Vec::new(),
            &theme,
        ));
        if claude.configured {
            let mut list = div().flex().flex_col().gap_3();
            match &self.accounts {
                None => {
                    list = list.child(match &self.accounts_error {
                        Some(error) => div().text_size(px(12.5)).text_color(theme.danger).child(error.clone()),
                        None => div().text_size(px(12.5)).text_color(theme.muted).child("Checking usage…"),
                    })
                }
                Some(accounts) => {
                    for (i, account) in accounts.iter().enumerate() {
                        list = list.child(self.claude_account(i, account, accounts.len(), window, cx));
                    }
                    let checked = accounts.iter().filter_map(|a| a.usage.as_ref().map(|u| u.checked_at.clone())).filter(|s| !s.is_empty()).min();
                    list = list.child(
                        div()
                            .flex()
                            .flex_wrap()
                            .items_center()
                            .gap_2()
                            .child(hint(checked.map(|c| format!("Usage checked {}", sui::time_ago(Some(&c), self.now))).unwrap_or_else(|| "Usage not checked yet".into()), &theme))
                            .child(btn("claude-refresh", "Refresh").small().ghost().glyph(Glyph::Restart).busy(self.busy("claude-usage")).on_click(cx.listener(|this, _, window, cx| {
                                if this.busy("claude-usage-check") {
                                    this.busy.insert("claude-usage".into());
                                    cx.notify();
                                } else {
                                    this.load_claude_accounts(true, window, cx);
                                }
                            }))),
                    );
                    list = list.children(self.error("claude-account", &theme));
                    list = list.child(self.auto_switch_row(cx));
                }
            }
            body = body.child(list);
        }
        let mode = if !claude.configured && self.claude_add == ClaudeAdd::Closed { ClaudeAdd::Choose } else { self.claude_add.clone() };
        body = body.child(match mode {
            ClaudeAdd::Closed => div()
                .flex()
                .child(btn("claude-add", "Add another account").small().glyph(Glyph::Plus).on_click(cx.listener(|this, _, _, cx| {
                    this.claude_add = ClaudeAdd::Choose;
                    this.errors.remove("claude");
                    cx.notify();
                })))
                .into_any_element(),
            ClaudeAdd::Paste => div()
                .flex()
                .flex_col()
                .gap_2()
                .child(div().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(gpui::StyledText::new("Paste a token from claude setup-token").with_highlights(vec![(19..37, gpui::HighlightStyle { background_color: Some(theme.code_bg), ..Default::default() })])))
                .child(
                    div()
                        .max_w(px(640.))
                        .flex()
                        .gap_2()
                        .child(div().flex_1().min_w_0().child(sui::field(&self.inputs.claude_token, self.inputs.claude_token.read(cx).focus_handle(cx).is_focused(window), true, &theme)))
                        .child(btn("claude-save-token", "Save token").primary().busy(self.busy("claude")).on_click(cx.listener(|this, _, window, cx| this.save_claude_token(window, cx))))
                        .child(btn("claude-back", "Back").ghost().on_click(cx.listener(|this, _, _, cx| {
                            this.claude_add = ClaudeAdd::Choose;
                            cx.notify();
                        }))),
                )
                .children(self.error("claude", &theme))
                .into_any_element(),
            ClaudeAdd::Code(url, _) => div()
                .flex()
                .flex_col()
                .gap_2()
                .child(div().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child("Approve access in the Claude tab, then paste the code it shows"))
                .child(
                    div()
                        .max_w(px(640.))
                        .flex()
                        .gap_2()
                        .child(div().flex_1().min_w_0().child(sui::field(&self.inputs.claude_code, self.inputs.claude_code.read(cx).focus_handle(cx).is_focused(window), true, &theme)))
                        .child(btn("claude-finish", "Finish sign-in").primary().busy(self.busy("claude")).on_click(cx.listener(|this, _, window, cx| this.finish_claude_login(window, cx))))
                        .child(btn("claude-cancel-code", "Cancel").ghost().on_click(cx.listener(|this, _, _, cx| {
                            this.claude_add = ClaudeAdd::Choose;
                            cx.notify();
                        }))),
                )
                .child(
                    div()
                        .flex()
                        .gap_1()
                        .text_size(px(12.))
                        .text_color(theme.faint)
                        .child("Tab didn’t open?")
                        .child(sui::link_text("claude-open-again", "Open the Claude sign-in page", &theme).on_click(move |_, _, cx| cx.open_url(&url))),
                )
                .children(self.error("claude", &theme))
                .into_any_element(),
            ClaudeAdd::Choose => div()
                .flex()
                .flex_col()
                .gap_2()
                .child(
                    div()
                        .flex()
                        .flex_wrap()
                        .gap_2()
                        .child(btn("claude-sign-in", "Sign in with Claude").primary().glyph(Glyph::Asterisk).busy(self.busy("claude")).on_click(cx.listener(|this, _, window, cx| this.start_claude_login(window, cx))))
                        .child(btn("claude-paste", "Paste a token instead").ghost().on_click(cx.listener(|this, _, window, cx| {
                            this.claude_add = ClaudeAdd::Paste;
                            let focus = this.inputs.claude_token.read(cx).focus_handle(cx);
                            focus.focus(window, cx);
                            cx.notify();
                        })))
                        .when(claude.configured, |d| {
                            d.child(btn("claude-cancel", "Cancel").ghost().on_click(cx.listener(|this, _, _, cx| {
                                this.claude_add = ClaudeAdd::Closed;
                                cx.notify();
                            })))
                        }),
                )
                .child(sui::code_hint(
                    &[
                        (
                            if claude.configured { "Sign in with the other account in the Claude tab. If claude.ai opens signed in to the current account, switch accounts there first. You can also run " } else { "Uses your Pro or Max subscription. You can also run " },
                            false,
                        ),
                        (" ent config claude ", true),
                        (".", false),
                    ],
                    &theme,
                ))
                .children(self.error("claude", &theme))
                .into_any_element(),
        });
        card("settings-claude", &theme).child(body).into_any_element()
    }

    fn claude_account(&self, index: usize, account: &ClaudeAccount, total: usize, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let name = account.name();
        let windows = account.usage.as_ref().map(|u| u.windows.clone()).unwrap_or_default();
        let status = account.usage.as_ref().map(|u| u.status.clone()).unwrap_or_default();
        let tone = if status == "unauthorized" {
            Some("Signed out")
        } else if status == "rejected" || windows.iter().any(|w| w.utilization >= 100.) {
            Some("Limit reached")
        } else if status == "allowed_warning" || windows.iter().any(|w| w.utilization >= 80.) {
            Some("Running low")
        } else {
            None
        };
        let renaming = self.renaming.as_deref() == Some(account.id.as_str());
        let id = account.id.clone();
        let head_row = div()
            .flex()
            .items_center()
            .gap_2p5()
            .child(div().flex_none().size(px(22.)).rounded_full().bg(theme.field).flex().items_center().justify_center().text_size(px(11.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.muted).child((index + 1).to_string()))
            .child(if renaming {
                div()
                    .flex_1().min_w_0()
                    .flex()
                    .gap_2()
                    .child(div().flex_1().min_w_0().max_w(px(280.)).child(sui::field(&self.inputs.claude_label, self.inputs.claude_label.read(cx).focus_handle(cx).is_focused(window), false, &theme)))
                    .child(btn("claude-rename-save", "Save").small().primary().on_click(cx.listener(|this, _, window, cx| this.save_claude_label(window, cx))))
                    .child(btn("claude-rename-cancel", "Cancel").small().ghost().on_click(cx.listener(|this, _, _, cx| {
                        this.renaming = None;
                        cx.notify();
                    })))
                    .into_any_element()
            } else {
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_wrap()
                    .items_center()
                    .gap_2()
                    .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(name.clone()))
                    .when(!account.label.is_empty() && !account.account.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(account.account.clone())))
                    .when(account.active, |d| d.child(badge("In use", Tone::Success, &theme)))
                    .when_some(tone, |d, tone| d.child(badge(tone, Tone::Warn, &theme)))
                    .into_any_element()
            })
            .when(!renaming, |d| {
                let (use_id, use_name, rename_id, rename_label, remove_id, remove_name) = (id.clone(), name.clone(), id.clone(), account.label.clone(), id.clone(), name.clone());
                let active = account.active;
                d.child(
                    div()
                        .flex_none()
                        .flex()
                        .items_center()
                        .gap_1()
                        .when(total > 1, |d| {
                            d.child(btn(("claude-up", index), "").small().ghost().glyph(Glyph::ChevronUp).tooltip("Move up").disabled(index == 0).on_click(cx.listener(move |this, _, window, cx| this.move_claude_account(index, index.wrapping_sub(1), window, cx))))
                                .child(btn(("claude-down", index), "").small().ghost().glyph(Glyph::ChevronDown).tooltip("Move down").disabled(index + 1 == total).on_click(cx.listener(move |this, _, window, cx| this.move_claude_account(index, index + 1, window, cx))))
                        })
                        .when(!account.active, |d| {
                            d.child(btn(("claude-use", index), "Use").small().disabled(self.busy("claude-account")).on_click(cx.listener(move |this, _, window, cx| {
                                this.change_account(Method::POST, format!("/api/v1/integrations/claude/accounts/{}/activate", api::escape(&use_id)), Some(json!({})), Some(format!("Sandboxes now use {use_name}")), window, cx)
                            })))
                        })
                        .child(btn(("claude-rename", index), "").small().ghost().glyph(Glyph::Pencil).tooltip("Rename").on_click(cx.listener(move |this, _, window, cx| {
                            this.renaming = Some(rename_id.clone());
                            let label = rename_label.clone();
                            this.inputs.claude_label.update(cx, |i, cx| {
                                i.set_text(label, cx);
                                i.select_all_text(cx);
                            });
                            let focus = this.inputs.claude_label.read(cx).focus_handle(cx);
                            focus.focus(window, cx);
                            cx.notify();
                        })))
                        .child(btn(("claude-remove", index), "").small().ghost().danger().glyph(Glyph::Trash).tooltip("Remove").on_click(cx.listener(move |this, _, window, cx| {
                            let body = if total <= 1 {
                                "This is the only Claude account. New and restarted sandboxes will not be signed in to Claude Code until you add one."
                            } else if active {
                                "Sandboxes will switch to the next account."
                            } else {
                                "The server forgets this account’s token."
                            };
                            this.ask(Confirm::RemoveClaude { id: remove_id.clone(), name: remove_name.clone(), body: body.into() }, window, cx)
                        }))),
                )
            });
        let usage_error = account.usage.as_ref().map(|u| u.error.clone()).filter(|e| !e.is_empty());
        div()
            .p_3()
            .rounded(px(10.))
            .border_1()
            .border_color(if account.active { theme.success.opacity(0.4) } else { theme.border })
            .bg(if account.active { theme.success.opacity(0.04) } else { theme.page })
            .flex()
            .flex_col()
            .gap_2p5()
            .child(head_row)
            .when(!windows.is_empty(), |d| {
                d.child(div().flex().flex_wrap().gap_x_5().gap_y_3().children(windows.iter().map(|w| {
                    let resets = sui::time_until(&w.resets_at, self.now).map(|r| format!(" · resets {r}")).unwrap_or_default();
                    sui::meter(w.label.clone(), w.utilization, format!("{}%{}", w.utilization.round(), resets), &theme)
                })))
            })
            .when_some(usage_error, |d, error| d.child(div().text_size(px(12.)).text_color(theme.warning).child(error)))
            .when(account.usage.is_none(), |d| d.child(hint("Usage not loaded yet", &theme)))
            .into_any_element()
    }

    fn auto_switch_row(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let switch = self.auto_switch();
        let count = self.accounts.as_ref().map(|a| a.len()).unwrap_or(0);
        let busy = self.busy("claude-auto-switch");
        let enabled = switch.enabled != busy;
        let name = |id: &str| self.accounts.iter().flatten().find(|a| a.id == id).map(|a| a.name()).unwrap_or_else(|| "another account".into());
        div()
            .pt_1()
            .flex()
            .flex_col()
            .gap_1p5()
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_3()
                    .child(sui::switch("claude-auto-switch", enabled, false, &theme).when(!busy, |d| d.on_click(cx.listener(move |this, _, window, cx| this.set_auto_switch(!enabled, window, cx)))))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(13.)).text_color(theme.text).child("Switch accounts automatically"))
                            .child(hint(
                                if count < 2 { "Needs a second account." } else { "At 90% of a limit, sandboxes move to the next account in the list. Reorder it with the arrows." },
                                &theme,
                            )),
                    ),
            )
            .when_some(switch.last_switch.clone(), |d, last| {
                d.child(hint(format!("Switched from {} to {} {}, because {}.", name(&last.from), name(&last.to), sui::time_ago(Some(&last.at), self.now), last.reason), &theme))
            })
            .children(self.error("claude-auto-switch", &theme))
            .into_any_element()
    }

    fn timezone_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let stored = self.me.as_ref().map(|m| m.timezone.clone()).unwrap_or_default();
        let device = sui::device_zone();
        let zone = if stored.is_empty() { device.clone().unwrap_or_else(|| "UTC".into()) } else { stored };
        let mut options: Vec<(String, String)> = sui::zones().into_iter().map(|z| (z.clone(), z.replace('_', " "))).collect();
        if !options.iter().any(|o| o.0 == zone) {
            options.insert(0, (zone.clone(), zone.replace('_', " ")));
        }
        let busy = self.busy("timezone");
        let select = self.select(Pick::Timezone, zone.replace('_', " "), options, zone.clone(), true, busy, cx);
        let description = div()
            .flex()
            .flex_wrap()
            .gap_x_1()
            .child("Routines run on this clock, and the dashboard shows their times in it. It is now")
            .child(div().font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(sui::zone_clock(&zone)))
            .child("there.");
        let body = card_body()
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_3()
                    .child(logo_box(Glyph::Clock, &theme))
                    .child(
                        div()
                            .flex_1().min_w_0()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(div().text_size(px(15.)).line_height(px(20.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Time zone"))
                            .child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(description)),
                    ),
            )
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_2()
                    .child(select)
                    .when_some(device.filter(|d| *d != zone), |d, device| {
                        let pick = device.clone();
                        d.child(btn("timezone-device", format!("Use this device’s zone ({})", device.replace('_', " "))).small().ghost().disabled(busy).on_click(cx.listener(move |this, _, window, cx| this.set_timezone(pick.clone(), window, cx))))
                    }),
            )
            .children(self.error("timezone", &theme));
        card("settings-timezone", &theme).child(body).into_any_element()
    }

    fn notifications_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let quiet = self.workspace.upgrade().map(|w| w.read(cx).quiet()).unwrap_or(false);
        let enabled = !quiet;
        let body = card_body()
            .child(head(
                Some(logo_box(Glyph::Bell, &theme).into_any_element()),
                "Notifications",
                vec![if enabled { badge("On", Tone::Success, &theme) } else { badge("Off", Tone::Plain, &theme) }.into_any_element()],
                Some("Get a notification on this device when a Claude session in one of your sandboxes needs you or finishes its turn, or a routine run fails, unless you are already looking at it. Each phone or computer is turned on separately.".into()),
                vec![sui::switch("notifications-switch", enabled, false, &theme)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.workspace.update(cx, |workspace, cx| workspace.set_quiet(enabled, cx)).ok();
                        this.toast(if enabled { "Notifications off for this device" } else { "Notifications on for this device" }, None, cx);
                        cx.notify();
                    }))
                    .into_any_element()],
                &theme,
            ))
            .when(enabled, |d| {
                d.child(div().flex().child(btn("notifications-test", "Send a test").small().on_click(cx.listener(|this, _, _, cx| {
                    crate::notify::send("ent", "This is a test notification.");
                    this.toast("Test notification sent", Some("It should arrive within a few seconds.".into()), cx);
                }))))
            });
        card("settings-notifications", &theme).child(body).into_any_element()
    }

    fn session_model_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let setting = self.integrations.as_ref().map(|i| i.session_model.clone()).unwrap_or_default();
        let busy = self.busy("session-model");
        let current = crate::models::choice(&setting.model);
        let mut models: Vec<(String, String)> = crate::models::MODELS.iter().map(|m| (m.value.to_string(), m.label.to_string())).collect();
        models.push((String::new(), crate::models::ACCOUNT_DEFAULT.to_string()));
        let model_text = models.iter().find(|m| m.0 == current).map(|m| m.1.clone()).unwrap_or_else(|| crate::models::label(&setting.model));
        let model_select = self.select(Pick::SessionModel, model_text, models, current, false, busy, cx);
        let body = card_body()
            .child(head(
                Some(logo_box(Glyph::Sparkles, &theme).into_any_element()),
                "Session model",
                Vec::new(),
                Some("The model new Claude sessions start with. You can pick another when starting a session, and change the session’s model from inside it.".into()),
                vec![model_select],
                &theme,
            ))
            .children(self.error("session-model", &theme));
        card("settings-session-model", &theme).child(body).into_any_element()
    }

    fn auto_stop_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let setting = self.integrations.as_ref().and_then(|i| i.auto_stop.clone()).unwrap_or_default();
        let server_default = if setting.server_default.is_empty() { "never".to_string() } else { setting.server_default.clone() };
        let mut options = vec![("default".to_string(), format!("Server default ({})", auto_stop_label(&server_default).to_lowercase()))];
        options.extend(auto_stop_options(&setting.auto_stop));
        let selected = if setting.auto_stop.is_empty() { "default".to_string() } else { setting.auto_stop.clone() };
        let text = options.iter().find(|o| o.0 == selected).map(|o| o.1.clone()).unwrap_or_default();
        let select = self.select(Pick::AutoStop, text, options, selected, false, self.busy("auto-stop"), cx);
        let mut description = div().flex().flex_col().gap_1().child("Stops your sandboxes cleanly after they sit idle this long: no Claude session working or waiting on a timer, no typing in a terminal or input on the desktop, no API calls, preview traffic or routine runs, and CPU under 10%. Their disks are kept and they start again as usual. A sandbox can override this on its page.");
        if !setting.stopped_retention.is_empty() {
            description = description.child(format!("This server deletes sandboxes that stay stopped for {}, with a warning 3 days before. Templates are kept.", human_auto_stop(auto_stop_seconds(&setting.stopped_retention))));
        }
        if setting.auto_stop == "never" {
            description = description.child("With Never, your sandboxes run until you stop them, even when nothing uses them.");
        }
        let body = card_body()
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_3()
                    .child(logo_box(Glyph::Stop, &theme))
                    .child(
                        div()
                            .flex_1().min_w_0()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(div().text_size(px(15.)).line_height(px(20.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Auto-stop"))
                            .child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(description)),
                    )
                    .child(select),
            )
            .children(self.error("auto-stop", &theme));
        card("settings-auto-stop", &theme).child(body).into_any_element()
    }

    fn toggle_card(&self, id: &'static str, which: Glyph, title: &str, enabled: bool, text: String, apply: fn(&mut Self, bool, &mut Window, &mut Context<Self>), cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let busy = self.busy(id);
        let enabled = enabled != busy;
        let body = card_body()
            .child(head(
                Some(logo_box(which, &theme).into_any_element()),
                title.to_string(),
                vec![if enabled { badge("On", Tone::Success, &theme) } else { badge("Off", Tone::Plain, &theme) }.into_any_element()],
                Some(text.into()),
                vec![sui::switch(SharedString::from(format!("{id}-switch")), enabled, false, &theme).when(!busy, |d| d.on_click(cx.listener(move |this, _, window, cx| apply(this, !enabled, window, cx)))).into_any_element()],
                &theme,
            ))
            .children(self.error(id, &theme));
        card(SharedString::from(format!("settings-{id}")), &theme).child(body).into_any_element()
    }

    fn sandbox_access_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let enabled = self.integrations.as_ref().is_some_and(|i| i.sandbox_access.enabled);
        self.toggle_card(
            "sandbox-access",
            Glyph::Sandbox,
            "ent in sandboxes",
            enabled,
            "Sandboxes get the ent CLI, the ent MCP server and the ent skills, so Claude Code can spin up more sandboxes and fan out work. Each sandbox has its own token that only reaches the sandboxes it created, never your other sandboxes or these settings. Turning this off revokes every sandbox token.".into(),
            Self::set_sandbox_access,
            cx,
        )
    }

    fn ai_search_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let enabled = self.integrations.as_ref().and_then(|i| i.ai_search.as_ref()).is_some_and(|a| a.enabled);
        let (command, alt) = if cfg!(target_os = "macos") { ("⌘", "⌥") } else { ("Ctrl+", "Alt+") };
        self.toggle_card(
            "ai-search",
            Glyph::Search,
            "Search sessions with Claude",
            enabled,
            format!("When a session search ({command}K, or typing after {alt}J) has no exact match, Haiku reads your session titles and prompts and suggests the ones you probably mean. It runs on your active Claude account."),
            Self::set_ai_search,
            cx,
        )
    }

    fn git_card(&self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let focused = |input: &Entity<TextInput>, cx: &App| input.read(cx).focus_handle(cx).is_focused(window);
        let body = div()
            .flex()
            .flex_col()
            .child(
                div().px_4().pt_4().pb_3().child(head(
                    Some(logo_box(Glyph::Branch, &theme).into_any_element()),
                    "Git identity",
                    Vec::new(),
                    Some("The author name and email for commits made inside sandboxes. Empty fields use your GitHub login and its noreply address.".into()),
                    Vec::new(),
                    &theme,
                )),
            )
            .child(
                div()
                    .px_4()
                    .pb_4()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .child(
                        div()
                            .flex()
                            .gap_3()
                            .child(div().flex_1().min_w_0().flex().flex_col().gap_1p5().child(sui::label("Name", &theme)).child(sui::field(&self.inputs.git_name, focused(&self.inputs.git_name, cx), false, &theme)))
                            .child(div().flex_1().min_w_0().flex().flex_col().gap_1p5().child(sui::label("Email", &theme)).child(sui::field(&self.inputs.git_email, focused(&self.inputs.git_email, cx), false, &theme))),
                    )
                    .children(self.error("git", &theme)),
            )
            .child(footer(&theme).justify_end().child(btn("git-save", "Save").primary().busy(self.busy("git")).on_click(cx.listener(|this, _, window, cx| this.save_git(window, cx)))));
        card("settings-git", &theme).child(body).into_any_element()
    }

    fn env_card(&self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let focused = |input: &Entity<TextInput>, cx: &App| input.read(cx).focus_handle(cx).is_focused(window);
        let mut table = div().flex().flex_col();
        if !self.env.is_empty() {
            table = table.child(table_head(&[("Key", 220.), ("Value", 0.)], &theme));
            for (i, var) in self.env.iter().enumerate() {
                let key = var.key.clone();
                table = table.child(
                    div()
                        .px_4()
                        .h(px(38.))
                        .flex()
                        .items_center()
                        .gap_3()
                        .border_t_1()
                        .border_color(theme.border)
                        .child(div().w(px(220.)).flex_none().truncate().font_family(MONO_FONT).text_size(px(12.)).text_color(theme.text).child(var.key.clone()))
                        .child(if var.secret {
                            div().flex_1().min_w_0().flex().items_center().gap_1p5().text_color(theme.muted).child(glyph(Glyph::Lock, 12., theme.muted)).child(div().font_family(MONO_FONT).text_size(px(12.)).child("••••••••••••"))
                        } else {
                            div().flex_1().min_w_0().truncate().font_family(MONO_FONT).text_size(px(12.)).text_color(theme.muted).child(var.value.clone())
                        })
                        .child(btn(("env-delete", i), "").small().quiet_danger().glyph(Glyph::Trash).tooltip(format!("Delete {}", var.key)).on_click(cx.listener(move |this, _, window, cx| this.ask(Confirm::DeleteEnv(key.clone()), window, cx)))),
                );
            }
        }
        let secret = self.env_secret;
        let body = div()
            .flex()
            .flex_col()
            .child(
                div().px_4().pt_4().pb_3().child(head(
                    Some(logo_box(Glyph::Braces, &theme).into_any_element()),
                    "Environment variables",
                    Vec::new(),
                    Some("Set in every sandbox, running ones too: new terminals and Claude sessions get a change within seconds. Secret values are never shown again.".into()),
                    Vec::new(),
                    &theme,
                )),
            )
            .when(self.env_failed, |d| d.child(self.load_failed("env-load-retry", "Could not load your environment variables.", cx)))
            .child(table)
            .child(
                footer(&theme)
                    .flex_wrap()
                    .child(div().w(px(200.)).child(sui::field(&self.inputs.env_key, focused(&self.inputs.env_key, cx), true, &theme)))
                    .child(div().flex_1().min_w_0().min_w(px(200.)).child(sui::field(&self.inputs.env_value, focused(&self.inputs.env_value, cx), true, &theme)))
                    .child(
                        div()
                            .id("env-secret")
                            .flex()
                            .items_center()
                            .gap_2()
                            .cursor_pointer()
                            .child(sui::switch("env-secret-switch", secret, false, &theme))
                            .child(div().text_size(px(13.)).text_color(theme.text).child("Secret"))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.env_secret = !secret;
                                cx.notify();
                            })),
                    )
                    .child(
                        if self.env_match.is_some() { btn("env-add", "Replace").primary() } else { btn("env-add", "Add").primary().glyph(Glyph::Plus) }
                            .busy(self.busy("env"))
                            .on_click(cx.listener(|this, _, window, cx| this.add_env(window, cx))),
                    )
                    .when_some(self.error("env", &theme), |d, e| d.child(div().w_full().child(e))),
            );
        card("settings-env", &theme).child(body).into_any_element()
    }

    fn tokens_card(&self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let zone = self.me.as_ref().map(|m| m.timezone.clone()).unwrap_or_default();
        let server = self.store.read(cx).server.clone();
        let mut body = div().flex().flex_col().child(
            div()
                .px_4()
                .pt_4()
                .pb_3()
                .flex()
                .items_start()
                .gap_3()
                .child(logo_box(Glyph::Key, &theme))
                .child(
                    div()
                        .flex_1().min_w_0()
                        .flex()
                        .flex_col()
                        .gap_1()
                        .child(div().text_size(px(15.)).line_height(px(20.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("API tokens"))
                        .child(sui::code_hint(&[("For the CLI, MCP server and scripts. ", false), (" ent login ", true), (" creates one for you.", false)], &theme)),
                )
                .child(btn("tokens-sign-out-everywhere", "Sign out everywhere").small().ghost().on_click(cx.listener(|this, _, window, cx| this.ask(Confirm::SignOutEverywhere, window, cx)))),
        );
        if self.tokens_failed {
            body = body.child(self.load_failed("tokens-load-retry", "Could not load your API tokens.", cx));
        }
        if let Some(token) = self.new_token.as_ref().filter(|t| !t.token.is_empty()) {
            let value = token.token.clone();
            body = body.child(
                div().px_4().pb_3().child(
                    div()
                        .p_3()
                        .rounded(px(10.))
                        .border_1()
                        .border_color(theme.success.opacity(0.35))
                        .bg(theme.success.opacity(0.06))
                        .flex()
                        .flex_col()
                        .gap_2()
                        .child(
                            div()
                                .flex()
                                .flex_wrap()
                                .items_center()
                                .gap_2()
                                .child(glyph(Glyph::CircleCheck, 16., theme.success))
                                .child(div().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(format!("Token “{}” created.", token.name)))
                                .child(div().text_size(px(12.)).text_color(theme.muted).child("Copy it now. You won’t see it again.")),
                        )
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .px_3()
                                .py_2()
                                .rounded(px(8.))
                                .bg(theme.code_bg)
                                .child(div().flex_1().min_w_0().truncate().font_family(MONO_FONT).text_size(px(12.)).text_color(theme.text).child(value.clone()))
                                .child(btn("token-copy", "Copy token").small().glyph(Glyph::Copy).on_click(cx.listener(move |this, _, _, cx| {
                                    cx.write_to_clipboard(ClipboardItem::new_string(value.clone()));
                                    this.toast("Copied", None, cx);
                                }))),
                        )
                        .child(sui::code_hint(&[("Scripts send it as ", false), (" Authorization: Bearer <token> ", true), (". The CLI uses it from ", false), (" ENT_TOKEN ", true), (" with ", false), (&format!(" ENT_URL={server} "), true), (".", false)], &theme)),
                ),
            );
        }
        if !self.tokens.is_empty() {
            body = body.child(table_head(&[("Name", 0.), ("Token", 110.), ("Created", 160.), ("Last used", 80.), ("Expires", 120.), ("", 26.)], &theme));
            for (i, token) in self.tokens.iter().enumerate() {
                let (id, name, connector) = (token.id.clone(), token.name.clone(), token.connector);
                body = body.child(
                    div()
                        .px_4()
                        .min_h(px(38.))
                        .py_1()
                        .flex()
                        .items_center()
                        .gap_3()
                        .border_t_1()
                        .border_color(theme.border)
                        .text_size(px(12.))
                        .text_color(theme.muted)
                        .child(div().flex_1().min_w_0().truncate().text_size(px(13.)).text_color(theme.text).child(token.name.clone()))
                        .child(div().w(px(110.)).flex_none().truncate().when(!token.connector, |d| d.font_family(MONO_FONT)).child(if token.connector { "Connected app".to_string() } else { format!("{}…", token.prefix) }))
                        .child(div().w(px(160.)).flex_none().truncate().child(sui::format_date(Some(&token.created_at), &zone)))
                        .child(div().w(px(80.)).flex_none().truncate().child(sui::time_ago(Some(&token.last_used_at), self.now)))
                        .child(div().w(px(120.)).flex_none().truncate().child(if token.connector {
                            "After 90 days unused".to_string()
                        } else if token.expires_at.is_empty() {
                            "Never".to_string()
                        } else {
                            sui::format_date(Some(&token.expires_at), &zone)
                        }))
                        .child(btn(("token-revoke", i), "").small().quiet_danger().glyph(Glyph::Trash).tooltip("Revoke").on_click(cx.listener(move |this, _, window, cx| {
                            this.ask(Confirm::RevokeToken { id: id.clone(), name: name.clone(), connector }, window, cx)
                        }))),
                );
            }
        }
        let expiry_text = TOKEN_EXPIRY.iter().find(|e| e.0 == self.token_expiry).map(|e| e.1).unwrap_or("Never expires").to_string();
        let expiry = self.select(Pick::TokenExpiry, expiry_text, TOKEN_EXPIRY.iter().map(|(v, l)| (v.to_string(), l.to_string())).collect(), self.token_expiry.clone(), false, false, cx);
        body = body.child(
            footer(&theme)
                .flex_wrap()
                .child(div().w(px(280.)).child(sui::field(&self.inputs.token_name, self.inputs.token_name.read(cx).focus_handle(cx).is_focused(window), false, &theme)))
                .child(expiry)
                .child(btn("token-create", "Create token").primary().glyph(Glyph::Plus).busy(self.busy("tokens")).on_click(cx.listener(|this, _, window, cx| this.create_token(window, cx))))
                .when_some(self.error("tokens", &theme), |d, e| d.child(div().w_full().child(e))),
        );
        card("settings-tokens", &theme).child(body).into_any_element()
    }

    fn load_failed(&self, id: &'static str, message: &'static str, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        div()
            .px_4()
            .pb_3()
            .flex()
            .flex_wrap()
            .items_center()
            .gap_2()
            .child(glyph(Glyph::Alert, 14., theme.muted))
            .child(div().text_size(px(12.5)).text_color(theme.muted).child(message))
            .child(btn(id, "Try again").small().ghost().on_click(cx.listener(|this, _, window, cx| this.reload(window, cx))))
            .into_any_element()
    }

    fn this_app_card(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let Some(workspace) = self.workspace.upgrade() else { return div().into_any_element() };
        let (servers, current, choice) = {
            let w = workspace.read(cx);
            (w.saved_servers().to_vec(), w.current_server().to_string(), w.theme_choice())
        };
        let update = self.store.read(cx).update.clone();
        let row = |i: usize| div().px_4().py_3().flex().items_center().gap_3().when(i > 0, |d| d.border_t_1().border_color(theme.border));
        let mut body = div().flex().flex_col().child(
            div()
                .px_4()
                .pt_4()
                .pb_3()
                .flex()
                .flex_col()
                .gap_1()
                .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("This app"))
                .child(hint("Servers you are signed in to, how ent looks, and its version.", &theme)),
        );
        for (i, saved) in servers.iter().enumerate() {
            let this_one = saved.url == current;
            let who = if saved.login.is_empty() { String::new() } else { format!("@{} · ", saved.login) };
            let detail = if this_one { format!("{who}connected now") } else { format!("{who}saved") };
            let (switch_url, remove_url) = (saved.url.clone(), saved.url.clone());
            body = body.child(
                row(1)
                    .child(crate::ui::dot(if this_one { theme.success } else { theme.faint }))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).truncate().child(api::host_of(&saved.url)))
                            .child(div().text_size(px(12.)).text_color(theme.faint).child(detail)),
                    )
                    .when(!this_one, |d| d.child(btn(("server-switch", i), "Switch").small().on_click(cx.listener(move |this, _, window, cx| this.command(Command::SwitchServer(switch_url.clone()), window, cx)))))
                    .child(btn(("server-remove", i), if this_one { "Sign out" } else { "Remove" }).small().ghost().on_click(cx.listener(move |this, _, window, cx| this.command(Command::RemoveServer(remove_url.clone()), window, cx)))),
            );
        }
        body = body.child(
            row(1)
                .child(div().flex_1().min_w_0().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child("Keep sign-ins to several ent servers and switch between them here, from the server name at the bottom of the sidebar, or with the command palette."))
                .child(btn("server-add", "Add a server").small().glyph(Glyph::Plus).on_click(cx.listener(|this, _, window, cx| this.command(Command::AddServer, window, cx)))),
        );
        let option = |id: &'static str, label: &'static str, value: ThemeChoice, cx: &mut Context<Self>| {
            let selected = choice == value;
            div()
                .id(id)
                .px_3()
                .h(px(28.))
                .flex()
                .items_center()
                .rounded(px(7.))
                .text_size(px(12.5))
                .cursor_pointer()
                .when(selected, |d| d.bg(theme.surface).border_1().border_color(theme.border_strong).text_color(theme.text))
                .when(!selected, |d| d.text_color(theme.muted).hover(|s| s.text_color(theme.text)))
                .child(label)
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.workspace.update(cx, |workspace, cx| workspace.set_theme(value, window, cx)).ok();
                    cx.notify();
                }))
        };
        body = body.child(
            row(1)
                .child(div().flex_1().min_w_0().text_size(px(13.)).text_color(theme.text).child("Appearance"))
                .child(div().flex().p_0p5().gap_0p5().rounded(px(9.)).bg(theme.field).child(option("theme-system", "System", ThemeChoice::System, cx)).child(option("theme-light", "Light", ThemeChoice::Light, cx)).child(option("theme-dark", "Dark", ThemeChoice::Dark, cx))),
        );
        body = body.child(
            row(1)
                .child(div().flex_1().min_w_0().text_size(px(13.)).text_color(theme.text).child(match update {
                    UpdateState::Ready => format!("Version {} · a newer one is installed, restart to use it", crate::updater::version_label()),
                    UpdateState::Available(_) => format!("Version {} · a newer one is available", crate::updater::version_label()),
                    UpdateState::Idle => format!("Version {} · updates install by themselves", crate::updater::version_label()),
                }))
                .child(if update == UpdateState::Ready {
                    btn("settings-restart", "Restart to update").small().primary().on_click(cx.listener(|this, _, window, cx| this.command(Command::RestartToUpdate, window, cx))).into_any_element()
                } else {
                    btn("settings-update", "Check for updates").small().on_click(cx.listener(|this, _, window, cx| this.command(Command::CheckForUpdates, window, cx))).into_any_element()
                }),
        );
        card("settings-this-app", &theme).child(body).into_any_element()
    }

    pub fn sandbox_name(&self, id: &str) -> String {
        self.logins.sandboxes.iter().find(|s| s.id == id).map(|s| s.name.clone()).unwrap_or_else(|| id.to_string())
    }
}

fn pct(used: u32, limit: u32) -> f64 {
    if limit == 0 { 0. } else { used as f64 * 100. / limit as f64 }
}

fn pick_key(pick: &Pick) -> String {
    match pick {
        Pick::SessionModel => "model".into(),
        Pick::AutoStop => "auto-stop".into(),
        Pick::Timezone => "timezone".into(),
        Pick::TokenExpiry => "token-expiry".into(),
        Pick::Grant => "grant".into(),
        Pick::SlackDefault(team, user) => format!("slack-{team}-{user}"),
    }
}

pub fn footer(theme: &Theme) -> gpui::Div {
    div().px_4().py_3().flex().items_center().gap_2().border_t_1().border_color(theme.border).bg(theme.page.opacity(0.5)).rounded_b(px(12.))
}

pub fn table_head(columns: &[(&str, f32)], theme: &Theme) -> gpui::Div {
    div()
        .px_4()
        .h(px(30.))
        .flex()
        .items_center()
        .gap_3()
        .border_t_1()
        .border_color(theme.border)
        .text_size(px(11.5))
        .font_weight(FontWeight::MEDIUM)
        .text_color(theme.faint)
        .children(columns.iter().map(|(label, width)| if *width > 0. { div().w(px(*width)).flex_none().flex().when(*label == "Actions", |d| d.justify_end()).child(label.to_string()) } else { div().flex_1().min_w_0().child(label.to_string()) }))
}

pub fn overlay(id: &'static str, size: gpui::Size<gpui::Pixels>, theme: &Theme, dismiss: impl Fn(&gpui::MouseDownEvent, &mut Window, &mut App) + 'static, content: AnyElement) -> AnyElement {
    deferred(
        anchored().position(point(px(0.), px(0.))).child(
            div()
                .id(id)
                .occlude()
                .w(size.width)
                .h(size.height)
                .bg(theme.overlay)
                .flex()
                .flex_col()
                .items_center()
                .pt(px(96.))
                .on_mouse_down(MouseButton::Left, dismiss)
                .child(content),
        ),
    )
    .with_priority(3)
    .into_any_element()
}

impl Render for SettingsPage {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let tabs = self.tabs(cx);
        let (subtitle, action, content): (String, Option<AnyElement>, AnyElement) = match self.tab {
            SettingsTab::General => {
                let search = self.settings_search_box(window, cx);
                ("Your integrations and defaults, applied to every sandbox you create.".into(), Some(search), self.render_general(window, cx))
            }
            SettingsTab::Passwords => {
                let search = self.settings_search_box(window, cx);
                let add = btn("logins-add", "Add login").primary().glyph(Glyph::Plus).on_click(cx.listener(|this, _, window, cx| this.open_login_editor(crate::settings_logins::Editing::Add, window, cx)));
                let action = div().flex_none().flex().items_center().gap_2().child(search).child(add).into_any_element();
                (
                    "Your ent password manager keeps the logins ent types into your sandboxes’ Chrome when Claude has to sign in. They stay encrypted on your ent server and Claude never sees them.".into(),
                    Some(action),
                    self.render_logins(window, cx),
                )
            }
            SettingsTab::Apps => {
                let search = self.settings_search_box(window, cx);
                (
                    "Apps Claude can use in your sandboxes. Connect one here, or Claude asks you in the chat when a task needs it. Sign-ins stay encrypted on your ent server and Claude never sees them.".into(),
                    Some(search),
                    self.render_apps(window, cx),
                )
            }
        };
        let confirm = self.render_confirm(window, cx);
        let editor = self.render_login_editor(window, cx);
        div()
            .size_full()
            .bg(theme.page)
            .flex()
            .flex_col()
            .child(
                div()
                    .w_full()
                    .max_w(px(1000.))
                    .mx_auto()
                    .px_8()
                    .pt(px(crate::workspace::TOOLBAR_HEIGHT))
                    .flex()
                    .flex_col()
                    .gap_4()
                    .child(div().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child("Settings"))
                    .child(tabs)
                    .child(div().flex().items_start().gap_4().pb_4().child(div().flex_1().min_w_0().text_size(px(13.)).line_height(px(19.)).text_color(theme.muted).child(subtitle)).children(action)),
            )
            .child(div().flex_1().min_w_0().min_h_0().w_full().max_w(px(1000.)).mx_auto().px_8().flex().flex_col().child(content))
            .children(confirm)
            .children(editor)
    }
}

impl Focusable for SettingsPage {
    fn focus_handle(&self, _: &App) -> FocusHandle {
        self.confirm_focus.clone()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn general() -> Vec<String> {
        SECTIONS.iter().map(|(label, _)| label.to_string()).chain(["Billing".to_string(), "This app".to_string()]).collect()
    }

    #[test]
    fn finds_settings_by_label_and_by_the_words_people_search_for() {
        assert_eq!(matching_settings("  ", &general(), &[]), None);
        assert_eq!(matching_settings("git", &general(), &[]).unwrap(), vec!["GitHub", "Git identity"]);
        assert_eq!(matching_settings("Sign  OUT", &general(), &[]).unwrap(), vec!["Account", "This app"]);
        assert_eq!(matching_settings("bill", &general(), &[]).unwrap(), vec!["Billing"]);
        assert_eq!(matching_settings("passwords", &general(), &[]).unwrap(), vec!["Password manager"]);
        assert_eq!(matching_settings("slack", &general(), &[]).unwrap(), vec!["Apps"]);
        assert_eq!(matching_settings("stop", &general(), &[]).unwrap(), vec!["Auto-stop"]);
        assert_eq!(matching_settings("webhook", &general(), &[]).unwrap().first().map(String::as_str), Some("GitHub"));
        assert_eq!(matching_settings("routine", &general(), &[]).unwrap().first().map(String::as_str), Some("Time zone"));
        assert!(matching_settings("zzz", &general(), &[]).unwrap().is_empty());
        let pages = vec![("Billing".to_string(), "plan invoice credit".to_string())];
        assert_eq!(matching_settings("invoice", &general(), &pages).unwrap(), vec!["Billing"]);
        let found = matching_settings("git", &general(), &[]).unwrap();
        assert_eq!(best_setting("git", &found), Some("Git identity".to_string()));
        let found = matching_settings("stop", &general(), &[]).unwrap();
        assert_eq!(best_setting("stop", &found), Some("Auto-stop".to_string()));
        assert_eq!(matching_settings("Settings", &general(), &[]).unwrap().len(), general().len() + 2);
        assert_eq!(matching_settings("sett", &general(), &[]).unwrap().first().map(String::as_str), general().first().map(String::as_str));
        assert!(matching_settings("se", &general(), &[]).unwrap().len() < general().len());
    }

    #[test]
    fn says_what_failed_above_a_terse_server_error() {
        let terse = ApiError { status: 500, message: "internal error".into(), link: None, fits: None };
        assert_eq!(api::failure_message(task_failure("env"), &terse), "Could not save the variable: internal error");
        assert_eq!(api::failure_message(task_failure("timezone"), &terse), "Could not save the setting: internal error");
        let sentence = ApiError { status: 400, message: "That key is reserved.".into(), link: None, fits: None };
        assert_eq!(api::failure_message("Could not save the variable", &sentence), "That key is reserved.");
        let empty = ApiError { status: 500, message: " ".into(), link: None, fits: None };
        assert_eq!(api::failure_message("Upload failed", &empty), "Upload failed.");
        let offline = ApiError { status: 0, message: "could not reach".into(), link: None, fits: None };
        assert_eq!(api::failure_message("Upload failed", &offline), "could not reach");
        assert_eq!(failed_confirm_title("Delete FOO?"), "Could not delete FOO");
        assert_eq!(failed_confirm_title("Revoke “ci”?"), "Could not revoke “ci”");
    }

    #[test]
    fn every_searchable_label_is_a_section_or_a_tab() {
        for (label, _) in SEARCHABLE {
            assert!(SECTIONS.iter().any(|(l, _)| *l == label) || ["This app", "Password manager", "Apps"].contains(&label), "{label}");
        }
    }
}
