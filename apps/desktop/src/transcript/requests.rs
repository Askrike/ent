use std::collections::{HashMap, HashSet};
use std::time::{Duration, Instant};

use gpui::{AnyElement, ClipboardItem, Context, Entity, FontWeight, SharedString, Subscription, Task, div, prelude::*, px};
use serde_json::{Value, json};

use super::format::{self, CardKind, LoginOutcome};
use super::kit;
use super::{Item, SessionView};
use crate::api::{self, AppRequest, EnvVar, LoginField, LoginRequest, SavedLogin, SecretRequest, SessionEvent};
use crate::input::{InputEvent, TextInput};
use crate::store::StoreEvent;
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
use crate::time::parse_rfc3339;

const SETTLED_PAY_SHOWN: Duration = Duration::from_secs(120);
const STRAY_CARD_DELAY_SECS: i64 = 4;
const CONNECT_WAIT_LIMIT_SECS: i64 = 600;
const REMOTE_DESKTOP: &str = "Sign in on a remote desktop";

pub struct RequestState {
    secrets: HashMap<String, SecretRequest>,
    logins: HashMap<String, LoginRequest>,
    apps: HashMap<String, AppRequest>,
    searched: HashSet<CardKind>,
    pays: Vec<(AppRequest, Instant)>,
    saved: Vec<SavedLogin>,
    saved_loaded: bool,
    env_keys: HashSet<String>,
    env_loaded: bool,
    busy: HashSet<String>,
    errors: HashMap<String, String>,
    secret_has_value: bool,
    login_form: Option<LoginForm>,
    after_failure: HashSet<String>,
    other_ways: HashSet<String>,
    picking_other: bool,
    poll: Option<Task<()>>,
    stray_seen: HashMap<String, i64>,
    stray_timer: Option<Task<()>>,
}

struct LoginForm {
    request_id: String,
    fields: Vec<(LoginField, Entity<TextInput>)>,
    opened: HashSet<String>,
    save: bool,
    _subscriptions: Vec<Subscription>,
}

impl RequestState {
    pub fn new() -> Self {
        Self {
            secrets: HashMap::new(),
            logins: HashMap::new(),
            apps: HashMap::new(),
            searched: HashSet::new(),
            pays: Vec::new(),
            saved: Vec::new(),
            saved_loaded: false,
            env_keys: HashSet::new(),
            env_loaded: false,
            busy: HashSet::new(),
            errors: HashMap::new(),
            secret_has_value: false,
            login_form: None,
            after_failure: HashSet::new(),
            other_ways: HashSet::new(),
            picking_other: false,
            poll: None,
            stray_seen: HashMap::new(),
            stray_timer: None,
        }
    }
}

fn default_fields() -> Vec<LoginField> {
    vec![
        LoginField { name: "username".into(), label: "Username or email".into(), kind: "text".into(), optional: false, hint: String::new() },
        LoginField { name: "password".into(), label: "Password".into(), kind: "secret".into(), optional: false, hint: String::new() },
        LoginField { name: "totp".into(), label: "2FA secret".into(), kind: "totp".into(), optional: true, hint: String::new() },
    ]
}

fn request_fields(request: &LoginRequest) -> Vec<LoginField> {
    if request.fields.is_empty() { default_fields() } else { request.fields.clone() }
}

fn field_hint(field: &LoginField) -> String {
    if !field.hint.is_empty() {
        return field.hint.clone();
    }
    if field.kind == "totp" { "The setup key behind the QR code. ent makes the six-digit codes, so Claude can sign in again later.".into() } else { String::new() }
}

fn collapsed_by_default(field: &LoginField) -> bool {
    field.optional && field.kind == "totp"
}

fn lower_label(label: &str) -> String {
    let mut chars = label.chars();
    match (chars.next(), chars.next()) {
        (Some(_), Some(second)) if second.is_ascii_uppercase() => label.to_string(),
        (Some(first), _) => format!("{}{}", first.to_lowercase(), &label[first.len_utf8()..]),
        _ => String::new(),
    }
}

fn fields_title(fields: &[LoginField]) -> String {
    let shown: Vec<&LoginField> = fields.iter().filter(|f| !f.optional || f.kind != "totp").collect();
    let names = shown.iter().map(|f| f.name.as_str()).collect::<Vec<_>>().join(",");
    if names == "username,password" {
        return "Username and password".into();
    }
    if shown.is_empty() || shown.len() > 3 {
        return "Enter your login details".into();
    }
    let labels: Vec<String> = shown.iter().enumerate().map(|(i, f)| if i == 0 { f.label.clone() } else { lower_label(&f.label) }).collect();
    if labels.len() == 1 {
        return labels[0].clone();
    }
    format!("{} and {}", labels[..labels.len() - 1].join(", "), labels[labels.len() - 1])
}

fn enter_fields_label(fields: &[LoginField]) -> String {
    let title = fields_title(fields);
    if title.starts_with("Enter ") { title } else { format!("Enter {}", lower_label(&title)) }
}

fn login_host(site: &str) -> String {
    let lower = site.trim().to_lowercase();
    let without_scheme = match lower.find("://") {
        Some(at) if lower[..at].chars().all(|c| c.is_ascii_alphabetic()) => &lower[at + 3..],
        _ => lower.as_str(),
    };
    let host = without_scheme.split(['/', '?', '#']).next().unwrap_or_default();
    let host = host.rsplit('@').next().unwrap_or_default();
    host.trim_start_matches("www.").split(':').next().unwrap_or_default().trim_end_matches('.').to_string()
}

fn host_under(host: &str, domains: &[String]) -> bool {
    domains.iter().any(|d| host == d || host.ends_with(&format!(".{d}")))
}

fn serves_request(login: &SavedLogin, request: &LoginRequest) -> bool {
    let host = login_host(&request.site);
    let sites: Vec<String> = std::iter::once(&login.site).chain(login.other_sites.iter()).map(|s| login_host(s)).collect();
    let login_domains = if login.domains.is_empty() { sites.clone() } else { login.domains.clone() };
    if host_under(&host, &login_domains) {
        return true;
    }
    let request_domains = if request.domains.is_empty() { vec![host.clone()] } else { request.domains.clone() };
    sites.iter().any(|s| host_under(s, &request_domains))
}

fn login_account(login: &SavedLogin) -> String {
    if !login.username.is_empty() {
        return login.username.clone();
    }
    let fields = if login.fields.is_empty() { default_fields() } else { login.fields.clone() };
    let filled: Vec<String> = match &login.filled {
        Some(filled) => fields.iter().filter(|f| filled.contains(&f.name)).filter(|f| f.kind != "totp").map(|f| f.label.clone()).collect(),
        None => fields.iter().filter(|f| f.kind != "totp").map(|f| f.label.clone()).collect(),
    };
    filled.join(" · ")
}

fn method_phrase(request: &LoginRequest) -> String {
    match request.method.as_str() {
        "here" => "in the sandbox’s Chrome".into(),
        "import" if !request.browser.is_empty() => format!("with cookies from {}", request.browser),
        "import" => "with cookies from your browser".into(),
        "password" => "with your saved login".into(),
        _ => String::new(),
    }
}

fn signin_command(request: &LoginRequest) -> String {
    let from = if request.state == "importing" && !request.browser.is_empty() { request.browser.split(" (").next().unwrap_or_default().to_lowercase() } else { String::new() };
    if from.is_empty() { format!("ent signin {}", request.id) } else { format!("ent signin {} --from {from}", request.id) }
}

fn other_browsers(request: &LoginRequest) -> Vec<String> {
    let locked: HashSet<&String> = request.needs_access.iter().collect();
    let mut names: Vec<String> = Vec::new();
    for browser in request.alternatives.iter().chain(request.terminals.iter().filter(|b| !locked.contains(b))) {
        if !names.contains(browser) && *browser != request.browser {
            names.push(browser.clone());
        }
    }
    names
}

fn here_description(site: &str) -> &'static str {
    if ["youtube.com", "google.com", "gmail.com"].contains(&format::site_name(site).as_str()) {
        "The sandbox’s own Chrome, on this app’s Desktop view. The surest way for Google accounts"
    } else {
        "The sandbox’s own Chrome, on this app’s Desktop view. No permissions needed"
    }
}

fn find_login<'a>(requests: impl Iterator<Item = &'a LoginRequest>, event: &SessionEvent, site: &str) -> Option<LoginRequest> {
    let all: Vec<&LoginRequest> = requests.collect();
    if !event.tool_use_id.is_empty() {
        if let Some(exact) = all.iter().find(|r| r.tool_use_id == event.tool_use_id) {
            return Some((*exact).clone());
        }
    }
    all.iter().rev().find(|r| r.tool_use_id.is_empty() && format::site_name(&r.site) == format::site_name(site) && r.created_at.as_str() >= event.time.get(..16).unwrap_or_default()).map(|r| (*r).clone())
}

fn app_mark(name: &str, theme: &Theme) -> gpui::Div {
    let initial = name.chars().find(|c| c.is_alphanumeric()).map(|c| c.to_uppercase().to_string()).unwrap_or_else(|| "?".into());
    div()
        .flex_none()
        .size(px(30.))
        .rounded(px(8.))
        .bg(theme.accent_soft)
        .flex()
        .items_center()
        .justify_center()
        .text_size(px(14.))
        .font_weight(FontWeight::SEMIBOLD)
        .text_color(theme.link)
        .child(initial)
}

fn connect_hint(auth_kind: &str, name: &str, claude_waiting: bool) -> String {
    let after = if claude_waiting { "Claude carries on by itself once it’s connected." } else { "Claude has stopped waiting, so tell it once it’s connected." };
    match auth_kind {
        "slack" => format!("Each step happens on the ent dashboard. Slack opens in your browser when it needs you. {after}"),
        "key" => format!("Paste your {name} key on the page that opens. {after}"),
        "custom" => format!("Add {name} on the page that opens, then connect it. {after}"),
        _ => format!("{name}’s sign-in opens in your browser. {after}"),
    }
}

fn claude_still_waiting(request: &AppRequest, now: i64) -> bool {
    parse_rfc3339(&request.created_at).is_none_or(|created| now - created < CONNECT_WAIT_LIMIT_SECS)
}

pub(super) struct StrayConnects {
    pub ready: Vec<AppRequest>,
    pub next_in_secs: Option<i64>,
}

pub(super) fn stray_connects(requests: &[AppRequest], sandbox_id: &str, session_id: &str, carded: &HashSet<String>, seen: &mut HashMap<String, i64>, now: i64) -> StrayConnects {
    let mut ready = Vec::new();
    let mut next_in_secs: Option<i64> = None;
    for request in requests {
        if request.pay() || !request.open() || request.sandbox_id != sandbox_id || request.claude_id != session_id || carded.contains(&request.tool_use_id) {
            continue;
        }
        let first_seen = *seen.entry(request.id.clone()).or_insert(now);
        let since = parse_rfc3339(&request.created_at).map_or(first_seen, |created| created.min(first_seen));
        let wait = since + STRAY_CARD_DELAY_SECS - now;
        if wait <= 0 {
            ready.push(request.clone());
        } else {
            next_in_secs = Some(next_in_secs.map_or(wait, |known| known.min(wait)));
        }
    }
    ready.sort_by(|a, b| a.created_at.cmp(&b.created_at).then_with(|| a.id.cmp(&b.id)));
    StrayConnects { ready, next_in_secs }
}

fn pay_title(request: &AppRequest) -> String {
    match request.state.as_str() {
        "paid" => format!("You paid {}; Claude runs the step again", request.app_name),
        "declined" => format!("You declined to pay {}", request.app_name),
        "expired" => format!("The payment for {} was not made in time; Claude was told", request.app_name),
        _ => format!("Pay for {}", request.app_name),
    }
}

impl SessionView {
    fn card_events(&self) -> Vec<(CardKind, SessionEvent, bool)> {
        self.items
            .iter()
            .filter_map(|item| match item {
                Item::Card { event, result } => format::card_kind(&event.tool).filter(|k| *k != CardKind::Question).map(|k| (k, event.clone(), result.is_some())),
                _ => None,
            })
            .collect()
    }

    pub(super) fn sync_requests(&mut self, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        {
            let store = store.read(cx);
            for request in &store.secret_requests {
                if !request.tool_use_id.is_empty() && request.claude_id == self.session_id {
                    let newer = self.requests.secrets.get(&request.tool_use_id).is_none_or(|known| known.updated_at <= request.updated_at);
                    if newer {
                        self.requests.secrets.insert(request.tool_use_id.clone(), request.clone());
                    }
                }
            }
            for request in &store.app_requests {
                if request.pay() {
                    if request.sandbox_id == self.sandbox_id && (request.claude_id.is_empty() || request.claude_id == self.session_id) {
                        self.requests.pays.retain(|(known, _)| known.id != request.id);
                        self.requests.pays.push((request.clone(), Instant::now()));
                    }
                    continue;
                }
                if !request.tool_use_id.is_empty() && request.claude_id == self.session_id {
                    let newer = self.requests.apps.get(&request.tool_use_id).is_none_or(|known| known.updated_at <= request.updated_at);
                    if newer {
                        self.requests.apps.insert(request.tool_use_id.clone(), request.clone());
                    }
                }
            }
            let logins: Vec<LoginRequest> = store.logins.iter().filter(|l| l.sandbox_id == self.sandbox_id).cloned().collect();
            for (kind, event, _) in self.card_events() {
                if kind != CardKind::Login {
                    continue;
                }
                let key = if event.tool_use_id.is_empty() { event.id.clone() } else { event.tool_use_id.clone() };
                if let Some(found) = find_login(logins.iter(), &event, &format::input_field(&event.input, "site")) {
                    let newer = self.requests.logins.get(&key).is_none_or(|known| known.updated_at <= found.updated_at);
                    if newer {
                        self.requests.logins.insert(key, found);
                    }
                }
            }
        }
        self.requests.pays.retain(|(request, at)| request.state == "asking" || at.elapsed() < SETTLED_PAY_SHOWN);
        self.ensure_request_poll(cx);
    }

    fn unsettled(&self) -> HashSet<CardKind> {
        let mut kinds = HashSet::new();
        for (kind, event, has_result) in self.card_events() {
            let key = if event.tool_use_id.is_empty() { event.id.clone() } else { event.tool_use_id.clone() };
            let open = match kind {
                CardKind::Secret => self.requests.secrets.get(&key).map(|r| r.state == "asking"),
                CardKind::Connect => self.requests.apps.get(&key).map(|r| r.state == "asking"),
                CardKind::Login => self.requests.logins.get(&key).map(|r| !matches!(r.state.as_str(), "signed_in" | "declined" | "credentials")),
                CardKind::Question => Some(false),
            };
            let wanted = match open {
                Some(open) => open,
                None => !has_result || !self.requests.searched.contains(&kind),
            };
            if wanted {
                kinds.insert(kind);
            }
        }
        kinds
    }

    fn ensure_request_poll(&mut self, cx: &mut Context<Self>) {
        if self.requests.poll.is_some() || self.client.is_none() || self.unsettled().is_empty() {
            return;
        }
        self.requests.poll = Some(cx.spawn(async move |this, cx| {
            loop {
                let Ok(Some((kinds, client, sandbox_id))) = this.update(cx, |this, _| {
                    let kinds = this.unsettled();
                    (!kinds.is_empty()).then(|| (kinds, this.client.clone(), this.sandbox_id.clone()))
                }) else {
                    break;
                };
                let Some(client) = client else { break };
                let fetch = cx.background_executor().spawn(async move {
                    let secrets = kinds.contains(&CardKind::Secret).then(|| client.get::<Vec<SecretRequest>>("/api/v1/secret-requests").ok()).flatten();
                    let apps = kinds.contains(&CardKind::Connect).then(|| client.get::<Vec<AppRequest>>("/api/v1/apps/requests").ok()).flatten();
                    let logins = kinds.contains(&CardKind::Login).then(|| client.get::<Vec<LoginRequest>>(&format!("{}/login-requests", api::sandbox_path(&sandbox_id))).ok()).flatten();
                    (kinds, secrets, apps, logins)
                });
                let (kinds, secrets, apps, logins) = fetch.await;
                if this.update(cx, |this, cx| this.merge_requests(kinds, secrets, apps, logins, cx)).is_err() {
                    break;
                }
                cx.background_executor().timer(Duration::from_secs(3)).await;
            }
            this.update(cx, |this, _| this.requests.poll = None).ok();
        }));
    }

    fn merge_requests(&mut self, kinds: HashSet<CardKind>, secrets: Option<Vec<SecretRequest>>, apps: Option<Vec<AppRequest>>, logins: Option<Vec<LoginRequest>>, cx: &mut Context<Self>) {
        for (kind, event, _) in self.card_events() {
            let key = if event.tool_use_id.is_empty() { event.id.clone() } else { event.tool_use_id.clone() };
            match kind {
                CardKind::Secret => {
                    if let Some(found) = secrets.as_ref().and_then(|list| list.iter().find(|r| !event.tool_use_id.is_empty() && r.tool_use_id == event.tool_use_id)) {
                        self.requests.secrets.insert(key, found.clone());
                    }
                }
                CardKind::Connect => {
                    if let Some(found) = apps.as_ref().and_then(|list| list.iter().find(|r| !event.tool_use_id.is_empty() && r.tool_use_id == event.tool_use_id)) {
                        self.requests.apps.insert(key, found.clone());
                    }
                }
                CardKind::Login => {
                    if let Some(found) = logins.as_ref().and_then(|list| find_login(list.iter(), &event, &format::input_field(&event.input, "site"))) {
                        self.requests.logins.insert(key, found);
                    }
                }
                CardKind::Question => {}
            }
        }
        for kind in kinds {
            self.requests.searched.insert(kind);
        }
        self.remeasure_cards();
        cx.notify();
    }

    fn remeasure_cards(&self) {
        for (index, item) in self.items.iter().enumerate() {
            if matches!(item, Item::Card { .. }) {
                self.list_state.remeasure_items(index + 1..index + 2);
            }
        }
    }

    pub(super) fn render_card(&mut self, index: usize, event: SessionEvent, result: Option<SessionEvent>, cx: &mut Context<Self>) -> AnyElement {
        match format::card_kind(&event.tool) {
            Some(CardKind::Question) => self.render_question(index, &event, result.as_ref(), cx),
            Some(CardKind::Secret) => self.secret_card(&event, result.as_ref(), cx),
            Some(CardKind::Login) => self.login_card(&event, result.as_ref(), cx),
            Some(CardKind::Connect) => self.connect_card(&event, result.as_ref(), cx),
            None => div().into_any_element(),
        }
    }

    pub(super) fn has_card_for(&self, tool_use_id: &str) -> bool {
        !tool_use_id.is_empty() && self.items.iter().any(|item| matches!(item, Item::Card { event, .. } if event.tool_use_id == tool_use_id))
    }

    fn carded_tool_uses(&self) -> HashSet<String> {
        self.items
            .iter()
            .filter_map(|item| match item {
                Item::Card { event, .. } if !event.tool_use_id.is_empty() => Some(event.tool_use_id.clone()),
                _ => None,
            })
            .collect()
    }

    fn wake_for_strays(&mut self, next_in_secs: Option<i64>, cx: &mut Context<Self>) {
        let Some(wait) = next_in_secs else { return };
        if self.requests.stray_timer.is_some() {
            return;
        }
        self.requests.stray_timer = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_millis(wait.max(0) as u64 * 1000 + 50)).await;
            this.update(cx, |this, cx| {
                this.requests.stray_timer = None;
                cx.notify();
            })
            .ok();
        }));
    }

    pub(super) fn render_docked_requests(&mut self, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let mut out = Vec::new();
        let Some(store) = self.store.clone() else { return out };
        let Some(session) = self.last_session.clone() else { return out };
        let carded = self.carded_tool_uses();
        let (login, strays, secret) = {
            let store = store.read(cx);
            let strays = stray_connects(&store.app_requests, &session.sandbox_id, &session.id, &carded, &mut self.requests.stray_seen, crate::time::now());
            (store.login_for_session(&session).cloned(), strays, store.secret_request_for_session(&session).cloned())
        };
        self.wake_for_strays(strays.next_in_secs, cx);
        let login_shown = login.as_ref().is_some_and(|l| self.requests.logins.values().any(|known| known.id == l.id));
        if let Some(login) = login.filter(|_| !login_shown) {
            out.push(self.login_panel(&login, cx));
        }
        for app in strays.ready {
            out.push(self.app_panel(&app, true, cx));
        }
        if let Some(secret) = secret.filter(|s| !self.has_card_for(&s.tool_use_id)) {
            out.push(self.secret_panel(&secret, cx));
        }
        let pays: Vec<AppRequest> = self.requests.pays.iter().map(|(r, _)| r.clone()).collect();
        for pay in pays {
            out.push(self.pay_card(&pay, cx));
        }
        out
    }

    fn act_request<T: Send + 'static>(
        &mut self,
        busy_key: String,
        failure: String,
        call: impl FnOnce(&api::Client) -> api::ApiResult<T> + Send + 'static,
        done: impl FnOnce(&mut SessionView, T, &mut Context<SessionView>) + 'static,
        cx: &mut Context<Self>,
    ) {
        let Some(store) = self.store.clone() else { return };
        if !self.requests.busy.insert(busy_key.clone()) {
            return;
        }
        self.requests.errors.remove(&busy_key);
        cx.notify();
        let task = store.update(cx, |store, cx| store.call(cx, call));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.requests.busy.remove(&busy_key);
                match result {
                    Ok(value) => {
                        done(this, value, cx);
                        this.refocus_composer_once_answered(cx);
                    }
                    Err(error) => {
                        this.requests.errors.insert(busy_key, error.message.clone());
                        if !failure.is_empty() {
                            if let Some(store) = this.store.clone() {
                                store.update(cx, |store, cx| store.fail(&failure, error, cx));
                            }
                        }
                    }
                }
                this.remeasure_cards();
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn secret_card(&mut self, event: &SessionEvent, result: Option<&SessionEvent>, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let request = if event.tool_use_id.is_empty() { None } else { self.requests.secrets.get(&event.tool_use_id).cloned() };
        let asked = request.as_ref().map(|r| r.name.clone()).filter(|n| !n.is_empty()).or_else(|| Some(format::input_field(&event.input, "name")).filter(|n| !n.is_empty())).unwrap_or_else(|| "a secret".into());
        if let Some(request) = request {
            if request.state == "asking" {
                return self.secret_panel(&request, cx);
            }
            return secret_settled(&request, &theme).into_any_element();
        }
        if let Some(result) = result {
            return kit::done_row(
                if result.is_error { "alert" } else { "key" },
                theme.faint,
                true,
                kit::line(vec![div().child("Claude asked for").into_any_element(), kit::strong(asked, &theme).font_family(MONO_FONT).into_any_element()]),
                &theme,
            )
            .into_any_element();
        }
        let searching = !self.requests.searched.contains(&CardKind::Secret);
        let reason = format::input_field(&event.input, "reason");
        kit::card(&theme)
            .child(kit::card_head("clock", if searching { "Getting the card ready" } else { "Waiting for the sandbox" }, asked, theme.faint, &theme))
            .when(!reason.is_empty(), |d| d.child(kit::reason(reason, &theme)))
            .into_any_element()
    }

    fn secret_panel(&mut self, request: &SecretRequest, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        if self.secret_for.as_deref() != Some(request.id.as_str()) {
            self.secret_for = Some(request.id.clone());
            let name = request.name.clone();
            self.secret_name.update(cx, |input, cx| input.set_text(name, cx));
            self.secret_value.update(cx, |input, cx| input.set_text("", cx));
            self.requests.secret_has_value = false;
        }
        if !self.requests.env_loaded {
            self.requests.env_loaded = true;
            self.load_env_keys(cx);
        }
        let draft = self.secret_name.read(cx).text().trim().to_string();
        let problem = format::secret_name_problem(&draft);
        let replaces = problem.is_none() && self.requests.env_keys.contains(&draft);
        let has_value = !self.secret_value.read(cx).text().trim().is_empty();
        let busy = self.requests.busy.contains(&request.id);
        let error = self.requests.errors.get(&request.id).cloned();
        let ready = has_value && problem.is_none() && !busy;
        let declined = request.clone();
        kit::card(&theme)
            .child(kit::card_head("key", "Claude needs a secret", request.name.clone(), theme.link, &theme))
            .when(!request.reason.is_empty(), |d| d.child(kit::reason(request.reason.clone(), &theme)))
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(kit::label("Name", &theme))
                    .child(kit::field(&self.secret_name, true, problem.is_some(), &theme))
                    .when_some(problem, |d, problem| d.child(kit::error_text(problem, &theme)))
                    .when(replaces, |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(format!("Replaces the {draft} you already have")))),
            )
            .child(div().flex().flex_col().gap_1().child(kit::label("Value", &theme)).child(kit::field(&self.secret_value, true, false, &theme)))
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_1p5()
                    .text_size(px(12.))
                    .text_color(theme.faint)
                    .child(kit::glyph("shield", 13., theme.faint))
                    .child("Saved encrypted in Settings → Environment and set in all your sandboxes. Claude gets the name, never the value."),
            )
            .when_some(error, |d, error| d.child(kit::error_text(error, &theme)))
            .child(
                div()
                    .flex()
                    .justify_end()
                    .gap_2()
                    .child(kit::pill_button("secret-decline", None, "Not now", false, &theme).on_click(cx.listener(move |this, _, window, cx| {
                        this.decline_secret(declined.clone(), cx);
                        this.focus_composer(window, cx);
                    })))
                    .child(
                        kit::pill_button("secret-save", Some("lock"), "Save", true, &theme)
                            .when(!ready, |d| d.opacity(0.45))
                            .on_click(cx.listener(|this, _, window, cx| {
                                this.save_secret(cx);
                                this.focus_composer(window, cx);
                            })),
                    ),
            )
            .into_any_element()
    }

    fn load_env_keys(&mut self, cx: &mut Context<Self>) {
        let Some(client) = self.client.clone() else { return };
        let task = cx.background_executor().spawn(async move { client.get::<Vec<EnvVar>>("/api/v1/env") });
        cx.spawn(async move |this, cx| {
            if let Ok(vars) = task.await {
                this.update(cx, |this, cx| {
                    this.requests.env_keys = vars.into_iter().map(|v| v.key).collect();
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    fn settle_secret(&mut self, updated: SecretRequest, cx: &mut Context<Self>) {
        if !updated.tool_use_id.is_empty() {
            self.requests.secrets.insert(updated.tool_use_id.clone(), updated.clone());
        }
        if let Some(store) = self.store.clone() {
            store.update(cx, |store, cx| {
                store.secret_requests.retain(|r| r.id != updated.id);
                if updated.open() {
                    store.secret_requests.push(updated.clone());
                }
                cx.notify();
            });
        }
    }

    pub(super) fn save_secret(&mut self, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let Some(id) = self.secret_for.clone() else { return };
        let request = store.read(cx).secret_requests.iter().find(|r| r.id == id).cloned().or_else(|| self.requests.secrets.values().find(|r| r.id == id).cloned());
        let Some(request) = request else { return };
        let name = self.secret_name.read(cx).text().trim().to_string();
        let value = self.secret_value.read(cx).text().to_string();
        if let Some(problem) = format::secret_name_problem(&name) {
            self.requests.errors.insert(request.id.clone(), problem.to_string());
            cx.notify();
            return;
        }
        if value.trim().is_empty() {
            self.requests.errors.insert(request.id.clone(), "Paste a value first".to_string());
            cx.notify();
            return;
        }
        let path = format!("/api/v1/secret-requests/{}", api::escape(&request.id));
        self.act_request(
            request.id.clone(),
            String::new(),
            move |c| c.post::<SecretRequest>(&path, json!({ "name": name, "value": value })),
            |this, updated, cx| {
                this.secret_value.update(cx, |input, cx| input.set_text("", cx));
                this.settle_secret(updated, cx);
            },
            cx,
        );
    }

    fn decline_secret(&mut self, request: SecretRequest, cx: &mut Context<Self>) {
        let path = format!("/api/v1/secret-requests/{}/decline", api::escape(&request.id));
        self.act_request(request.id.clone(), String::new(), move |c| c.post::<SecretRequest>(&path, json!({})), |this, updated, cx| this.settle_secret(updated, cx), cx);
    }

    fn connect_card(&mut self, event: &SessionEvent, result: Option<&SessionEvent>, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let request = if event.tool_use_id.is_empty() { None } else { self.requests.apps.get(&event.tool_use_id).cloned() };
        let name = request.as_ref().map(|r| r.app_name.clone()).filter(|n| !n.is_empty()).or_else(|| Some(format::input_field(&event.input, "app")).filter(|n| !n.is_empty())).unwrap_or_else(|| "an app".into());
        if let Some(request) = request {
            if request.state == "asking" {
                return self.app_panel(&request, result.is_none(), cx);
            }
            let (icon, color, muted) = match request.state.as_str() {
                "connected" => ("circleCheck", theme.success, false),
                "declined" => ("x", theme.faint, true),
                _ => ("clock", theme.faint, true),
            };
            let lead = match request.state.as_str() {
                "connected" => "Connected",
                "declined" => "You declined to connect",
                _ => "The request to connect",
            };
            let mut parts = vec![div().child(lead).into_any_element(), kit::strong(request.app_label(), &theme).into_any_element()];
            if request.state == "expired" {
                parts.push(div().child("expired").into_any_element());
            }
            return kit::done_row(
                icon,
                color,
                muted,
                div().flex().flex_col().child(kit::line(parts)).when(!request.error.is_empty(), |d| d.child(kit::detail(request.error.clone(), &theme))),
                &theme,
            )
            .into_any_element();
        }
        if let Some(result) = result {
            let text: String = result.text.trim().chars().take(400).collect();
            let text = if text.is_empty() { format!("Claude asked to connect {name}") } else { text };
            return kit::done_row(if result.is_error { "alert" } else { "plug" }, theme.faint, true, div().child(text), &theme).into_any_element();
        }
        let searching = !self.requests.searched.contains(&CardKind::Connect);
        let reason = format::input_field(&event.input, "reason");
        kit::card(&theme)
            .child(kit::card_head("clock", if searching { "Getting the Connect card ready" } else { "Waiting for the sandbox" }, name, theme.faint, &theme))
            .when(!reason.is_empty(), |d| d.child(kit::reason(reason, &theme)))
            .into_any_element()
    }

    fn app_panel(&mut self, request: &AppRequest, tool_waiting: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let claude_waiting = tool_waiting && claude_still_waiting(request, crate::time::now());
        let busy = self.requests.busy.contains(&request.id);
        let error = if request.error.is_empty() { self.requests.errors.get(&request.id).cloned() } else { Some(request.error.clone()) };
        let url = request.connect_url.clone();
        let declined = request.clone();
        kit::card(&theme)
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2p5()
                    .child(app_mark(&request.app_name, &theme))
                    .child(
                        div()
                            .flex()
                            .flex_col()
                            .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Claude wants to connect"))
                            .child(div().text_size(px(12.)).text_color(theme.muted).child(request.app_label())),
                    ),
            )
            .when(!request.reason.is_empty(), |d| d.child(kit::reason(request.reason.clone(), &theme)))
            .when_some(error, |d, error| d.child(kit::error_text(error, &theme)))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(div().flex_1().min_w_0().text_size(px(12.)).text_color(theme.faint).child(connect_hint(&request.auth_kind, &request.app_name, claude_waiting)))
                    .child(
                        kit::pill_button(SharedString::from(format!("app-decline-{}", request.id)), None, "Not now", false, &theme)
                            .when(busy, |d| d.opacity(0.45))
                            .on_click(cx.listener(move |this, _, _, cx| this.answer_app(declined.clone(), "decline", cx))),
                    )
                    .when(!url.is_empty(), |d| {
                        d.child(kit::pill_button(SharedString::from(format!("app-connect-{}", request.id)), Some("external"), "Connect", true, &theme).on_click(move |_, _, cx| cx.open_url(&url)))
                    }),
            )
            .into_any_element()
    }

    fn answer_app(&mut self, request: AppRequest, action: &'static str, cx: &mut Context<Self>) {
        let path = format!("/api/v1/apps/requests/{}/{action}", api::escape(&request.id));
        let failure = if action == "paid" { "Could not tell Claude".to_string() } else if request.pay() { format!("Could not decline {}", request.app_name) } else { String::new() };
        self.act_request(
            request.id.clone(),
            failure,
            move |c| c.post::<AppRequest>(&path, json!({})),
            |this, updated, cx| {
                if updated.pay() {
                    this.requests.pays.retain(|(known, _)| known.id != updated.id);
                    this.requests.pays.push((updated.clone(), Instant::now()));
                } else if !updated.tool_use_id.is_empty() {
                    this.requests.apps.insert(updated.tool_use_id.clone(), updated.clone());
                }
                if let Some(store) = this.store.clone() {
                    store.update(cx, |store, cx| {
                        store.app_requests.retain(|r| r.id != updated.id);
                        if updated.open() {
                            store.app_requests.push(updated.clone());
                        }
                        cx.notify();
                    });
                }
            },
            cx,
        );
    }

    fn pay_card(&mut self, request: &AppRequest, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        if request.state != "asking" {
            let (icon, color, muted) = match request.state.as_str() {
                "paid" => ("circleCheck", theme.success, false),
                "declined" => ("x", theme.faint, true),
                _ => ("clock", theme.faint, true),
            };
            return kit::done_row(icon, color, muted, div().child(pay_title(request)), &theme).into_any_element();
        }
        let busy = self.requests.busy.contains(&request.id);
        let host = Some(api::host_of(&request.connect_url).trim_start_matches("www.").to_string()).filter(|h| !h.is_empty()).unwrap_or_else(|| request.app_name.clone());
        let url = request.connect_url.clone();
        let (declined, paid) = (request.clone(), request.clone());
        kit::card(&theme)
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2p5()
                    .child(app_mark(&request.app_name, &theme))
                    .child(
                        div()
                            .flex()
                            .flex_col()
                            .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Claude needs a payment to continue"))
                            .child(div().text_size(px(12.)).text_color(theme.muted).child(request.app_name.clone())),
                    ),
            )
            .when(!request.reason.is_empty(), |d| d.child(kit::reason(request.reason.clone(), &theme)))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0().text_size(px(12.)).text_color(theme.faint).child(format!("Pay on {host}, in your own browser. Then press I’ve paid and Claude runs the step again.")))
                    .child(
                        kit::pill_button(SharedString::from(format!("pay-decline-{}", request.id)), None, "Decline", false, &theme)
                            .when(busy, |d| d.opacity(0.45))
                            .on_click(cx.listener(move |this, _, _, cx| this.answer_app(declined.clone(), "decline", cx))),
                    )
                    .child(
                        kit::pill_button(SharedString::from(format!("pay-paid-{}", request.id)), None, "I’ve paid", false, &theme)
                            .when(busy, |d| d.opacity(0.45))
                            .on_click(cx.listener(move |this, _, _, cx| this.answer_app(paid.clone(), "paid", cx))),
                    )
                    .child(kit::pill_button(SharedString::from(format!("pay-open-{}", request.id)), Some("external"), "Pay", true, &theme).on_click(move |_, _, cx| cx.open_url(&url))),
            )
            .into_any_element()
    }

    fn login_card(&mut self, event: &SessionEvent, result: Option<&SessionEvent>, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let key = if event.tool_use_id.is_empty() { event.id.clone() } else { event.tool_use_id.clone() };
        let request = self.requests.logins.get(&key).cloned();
        let site = format::input_field(&event.input, "site");
        let result = result.filter(|r| !format::moved_to_background(&r.text));
        if let Some(result) = result {
            let outcome = format::login_outcome(&result.text, result.is_error);
            let site = request.as_ref().map(|r| r.site.clone()).unwrap_or(site);
            let method = request.as_ref().filter(|_| outcome == LoginOutcome::SignedIn).map(method_phrase).unwrap_or_default();
            let detail = match outcome {
                LoginOutcome::Failed => request.as_ref().map(|r| r.failure.clone()).filter(|f| !f.is_empty()).unwrap_or_else(|| result.text.chars().take(200).collect()),
                LoginOutcome::Credentials => request.as_ref().map(|r| r.detail.clone()).unwrap_or_default(),
                _ => String::new(),
            };
            return login_settled(outcome, &site, &if method.is_empty() { detail } else { method }, &theme).into_any_element();
        }
        if let Some(request) = request {
            return self.login_panel(&request, cx);
        }
        let searching = !self.requests.searched.contains(&CardKind::Login);
        let reason = format::input_field(&event.input, "reason");
        kit::card(&theme)
            .child(kit::card_head("clock", if searching { "Getting the sign-in ready" } else { "Waiting for the sandbox" }, format::site_name(&site), theme.faint, &theme))
            .when(!reason.is_empty(), |d| d.child(kit::reason(reason, &theme)))
            .into_any_element()
    }

    fn answer_login(&mut self, request: &LoginRequest, body: Value, cx: &mut Context<Self>) {
        let path = format!("{}/login-requests/{}/answer", api::sandbox_path(&request.sandbox_id), api::escape(&request.id));
        let password = body.get("action").and_then(Value::as_str) == Some("password");
        let here = body.get("action").and_then(Value::as_str) == Some("here");
        let sandbox_id = request.sandbox_id.clone();
        self.act_request(
            request.id.clone(),
            if password { String::new() } else { "Could not send that to the sandbox".to_string() },
            move |c| c.post::<LoginRequest>(&path, body),
            move |this, updated, cx| {
                this.requests.after_failure.remove(&updated.id);
                let keys: Vec<String> = this.requests.logins.iter().filter(|(_, r)| r.id == updated.id).map(|(k, _)| k.clone()).collect();
                for key in keys {
                    this.requests.logins.insert(key, updated.clone());
                }
                if let Some(store) = this.store.clone() {
                    store.update(cx, |store, cx| {
                        store.logins.retain(|l| l.id != updated.id);
                        if updated.open() {
                            store.logins.push(updated.clone());
                        }
                        if here {
                            cx.emit(StoreEvent::ShowDesktop(sandbox_id.clone()));
                        }
                        cx.notify();
                    });
                }
            },
            cx,
        );
    }

    fn ensure_login_form(&mut self, request: &LoginRequest, cx: &mut Context<Self>) {
        if self.requests.login_form.as_ref().is_some_and(|f| f.request_id == request.id) {
            return;
        }
        let fields = request_fields(request);
        let mut subscriptions = Vec::new();
        let mut entries = Vec::new();
        for field in fields {
            let placeholder = if field.kind == "totp" { "JBSW Y3DP EHPK 3PXP" } else { "" };
            let masked = field.kind == "secret";
            let input = cx.new(|cx| {
                let input = TextInput::new(cx, placeholder);
                if masked { input.masked() } else { input }
            });
            let id = request.id.clone();
            subscriptions.push(cx.subscribe(&input, move |this: &mut SessionView, _, event: &InputEvent, cx| match event {
                InputEvent::Submit => this.submit_login_form(&id, cx),
                InputEvent::Changed => cx.notify(),
                _ => {}
            }));
            entries.push((field, input));
        }
        self.requests.login_form = Some(LoginForm { request_id: request.id.clone(), fields: entries, opened: HashSet::new(), save: true, _subscriptions: subscriptions });
        if !self.requests.saved_loaded {
            self.requests.saved_loaded = true;
            if let Some(client) = self.client.clone() {
                let task = cx.background_executor().spawn(async move { client.get::<Vec<SavedLogin>>("/api/v1/logins") });
                cx.spawn(async move |this, cx| {
                    if let Ok(saved) = task.await {
                        this.update(cx, |this, cx| {
                            this.requests.saved = saved;
                            this.remeasure_cards();
                            cx.notify();
                        })
                        .ok();
                    }
                })
                .detach();
            }
        }
    }

    fn submit_login_form(&mut self, request_id: &str, cx: &mut Context<Self>) {
        let Some(form) = self.requests.login_form.as_ref().filter(|f| f.request_id == request_id) else { return };
        let mut values = serde_json::Map::new();
        for (field, input) in &form.fields {
            let raw = input.read(cx).text().to_string();
            let value = if field.kind == "secret" { raw } else { raw.trim().to_string() };
            if !value.is_empty() {
                values.insert(field.name.clone(), Value::String(value));
            } else if !field.optional {
                self.requests.errors.insert(request_id.to_string(), format!("Enter the {}.", field.label.to_lowercase()));
                cx.notify();
                return;
            }
        }
        let save = form.save;
        let Some(request) = self.requests.logins.values().find(|r| r.id == request_id).cloned().or_else(|| self.store.as_ref().and_then(|s| s.read(cx).logins.iter().find(|l| l.id == request_id).cloned())) else { return };
        self.answer_login(&request, json!({ "action": "password", "values": values, "save": save }), cx);
    }

    fn route_row(&self, id: SharedString, icon: &str, label: String, description: String, theme: &Theme) -> gpui::Stateful<gpui::Div> {
        let hover = theme.hover;
        div()
            .id(id)
            .flex()
            .items_center()
            .gap_2p5()
            .px_3()
            .py_2()
            .rounded(px(9.))
            .border_1()
            .border_color(theme.border)
            .cursor_pointer()
            .hover(move |s| s.bg(hover))
            .child(kit::glyph(icon, 15., theme.muted))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .child(div().text_size(px(13.)).text_color(theme.text).child(label))
                    .child(div().text_size(px(12.)).text_color(theme.muted).child(description)),
            )
            .child(kit::glyph("chevronRight", 14., theme.faint))
    }

    fn login_route(&self, request: &LoginRequest, suffix: &str, icon: &str, label: String, description: String, body: Value, theme: &Theme, cx: &mut Context<Self>) -> gpui::Stateful<gpui::Div> {
        let request = request.clone();
        self.route_row(SharedString::from(format!("login-route-{}-{suffix}", request.id)), icon, label, description, theme)
            .on_click(cx.listener(move |this, _, _, cx| this.answer_login(&request, body.clone(), cx)))
    }

    fn login_footer(&self, request: &LoginRequest, actions: Vec<AnyElement>, theme: &Theme) -> gpui::Div {
        let ago = crate::time::ago_phrase(&request.created_at);
        div()
            .flex()
            .items_center()
            .gap_2()
            .child(div().flex_1().min_w_0().truncate().text_size(px(12.)).text_color(theme.faint).child(if ago.is_empty() { request.sandbox_name.clone() } else { format!("{} · {ago}", request.sandbox_name) }))
            .children(actions)
    }

    fn other_routes(&self, request: &LoginRequest, theme: &Theme, cx: &mut Context<Self>) -> gpui::Div {
        let open = self.requests.other_ways.contains(&request.id) || ["youtube.com", "google.com", "gmail.com"].contains(&format::site_name(&request.site).as_str());
        let id = request.id.clone();
        let site = format::site_name(&request.site);
        let mut block = div().flex().flex_col().gap_1p5().child(
            div()
                .id(SharedString::from(format!("login-other-{}", request.id)))
                .flex()
                .items_center()
                .gap_1p5()
                .cursor_pointer()
                .text_size(px(12.5))
                .child(kit::glyph(if open { "chevronDown" } else { "chevronRight" }, 13., theme.muted))
                .child(div().font_weight(FontWeight::MEDIUM).text_color(theme.text).child("Other ways to sign in"))
                .child(div().flex_1().min_w_0().truncate().text_color(theme.faint).child("Remote desktop or your browser’s cookies"))
                .on_click(cx.listener(move |this, _, _, cx| {
                    if !this.requests.other_ways.remove(&id) {
                        this.requests.other_ways.insert(id.clone());
                    }
                    this.remeasure_cards();
                    cx.notify();
                })),
        );
        if open {
            block = block.child(self.login_route(request, "here", "monitor", REMOTE_DESKTOP.into(), here_description(&request.site).into(), json!({ "action": "here" }), theme, cx));
            if request.terminals.len() > 1 {
                for browser in request.terminals.clone() {
                    let description = if request.needs_access.contains(&browser) { "Needs Full Disk Access for your terminal first. ent shows you how".to_string() } else { format!("ent on your computer copies only {site}’s cookies") };
                    block = block.child(self.login_route(request, &format!("import-{browser}"), "download", format!("Copy from {browser}"), description, json!({ "action": "import", "browser": browser }), theme, cx));
                }
            } else {
                let (label, description, body) = match request.terminals.first() {
                    Some(browser) => (
                        format!("Copy from {browser}"),
                        if request.needs_access.contains(browser) { "Needs Full Disk Access for your terminal first. ent shows you how".to_string() } else { format!("ent on your computer copies only {site}’s cookies") },
                        json!({ "action": "import", "browser": browser }),
                    ),
                    None => ("Copy from your browser".to_string(), format!("ent on your computer copies {site}’s cookies from a browser you’re signed in with"), json!({ "action": "import" })),
                };
                block = block.child(self.login_route(request, "import", "download", label, description, body, theme, cx));
            }
        }
        block
    }

    fn password_form(&mut self, request: &LoginRequest, theme: &Theme, cx: &mut Context<Self>) -> gpui::Div {
        self.ensure_login_form(request, cx);
        let busy = self.requests.busy.contains(&request.id);
        let saved: Vec<SavedLogin> = self.requests.saved.iter().filter(|l| serves_request(l, request)).cloned().collect();
        let others: Vec<SavedLogin> = self.requests.saved.iter().filter(|l| !serves_request(l, request)).cloned().collect();
        let site = format::site_name(&request.site);
        let mut form = div().flex().flex_col().gap_2();
        if !saved.is_empty() {
            for login in &saved {
                let loginid = login.id.clone();
                let request = request.clone();
                form = form.child(
                    self.route_row(SharedString::from(format!("login-saved-{}", login.id)), "key", "Use saved login".into(), login_account(login), theme)
                        .on_click(cx.listener(move |this, _, _, cx| this.answer_login(&request, json!({ "action": "password", "loginId": loginid }), cx))),
                );
            }
            form = form.child(div().text_size(px(12.)).text_color(theme.faint).child("or enter another"));
        }
        let Some(login_form) = self.requests.login_form.as_ref() else { return form };
        for (field, input) in &login_form.fields {
            if collapsed_by_default(field) && !login_form.opened.contains(&field.name) {
                let name = field.name.clone();
                form = form.child(
                    div()
                        .id(SharedString::from(format!("login-add-{}-{}", request.id, field.name)))
                        .flex()
                        .items_center()
                        .gap_1()
                        .cursor_pointer()
                        .text_size(px(12.5))
                        .text_color(theme.link)
                        .child(kit::glyph("plus", 12., theme.link))
                        .child(format!("Add a {}", field.label))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            if let Some(form) = this.requests.login_form.as_mut() {
                                form.opened.insert(name.clone());
                            }
                            this.remeasure_cards();
                            cx.notify();
                        })),
                );
                continue;
            }
            let hint = field_hint(field);
            form = form.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(
                        div()
                            .flex()
                            .gap_1()
                            .child(kit::label(field.label.clone(), theme))
                            .when(field.optional, |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child("optional"))),
                    )
                    .child(kit::field(input, field.kind == "totp", false, theme))
                    .when(!hint.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(hint))),
            );
        }
        let save = login_form.save;
        let id = request.id.clone();
        form = form
            .child(
                div()
                    .id(SharedString::from(format!("login-save-{}", request.id)))
                    .flex()
                    .items_center()
                    .gap_2()
                    .cursor_pointer()
                    .text_size(px(12.5))
                    .child(
                        div()
                            .flex_none()
                            .w(px(28.))
                            .h(px(16.))
                            .rounded_full()
                            .bg(if save { theme.link } else { theme.border_strong })
                            .flex()
                            .when(save, |d| d.justify_end())
                            .p(px(2.))
                            .child(div().size(px(12.)).rounded_full().bg(gpui::white())),
                    )
                    .child(div().text_color(theme.text).child("Save in your ent password manager"))
                    .child(div().text_color(theme.faint).child("so Claude can sign in again by itself"))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        if let Some(form) = this.requests.login_form.as_mut().filter(|f| f.request_id == id) {
                            form.save = !form.save;
                        }
                        cx.notify();
                    })),
            )
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_1p5()
                    .text_size(px(12.))
                    .text_color(theme.faint)
                    .child(kit::glyph("shield", 13., theme.faint))
                    .child("Encrypted on your ent server. Claude never sees these; it can only have ent type them into the sandbox’s Chrome."),
            );
        if !others.is_empty() {
            let picking = self.requests.picking_other;
            let mut block = div()
                .flex()
                .flex_col()
                .gap_1()
                .child(kit::label("Or use a login saved for another site", theme))
                .child(
                    div()
                        .id(SharedString::from(format!("login-pick-{}", request.id)))
                        .flex()
                        .items_center()
                        .justify_between()
                        .px_3()
                        .py_1p5()
                        .rounded(px(8.))
                        .border_1()
                        .border_color(theme.border_strong)
                        .cursor_pointer()
                        .text_size(px(13.))
                        .text_color(theme.muted)
                        .child("Pick a login…")
                        .child(kit::glyph("chevronDown", 13., theme.faint))
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.requests.picking_other = !this.requests.picking_other;
                            this.remeasure_cards();
                            cx.notify();
                        })),
                );
            if picking {
                for login in others {
                    let request = request.clone();
                    let loginid = login.id.clone();
                    let hover = theme.hover;
                    block = block.child(
                        div()
                            .id(SharedString::from(format!("login-other-pick-{}", login.id)))
                            .px_3()
                            .py_1()
                            .rounded(px(6.))
                            .cursor_pointer()
                            .hover(move |s| s.bg(hover))
                            .text_size(px(13.))
                            .text_color(theme.text)
                            .child(format!("{} · {}", format::site_name(&login.site), login_account(&login)))
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.requests.picking_other = false;
                                this.answer_login(&request, json!({ "action": "password", "loginId": loginid }), cx)
                            })),
                    );
                }
            }
            block = block.child(div().text_size(px(12.)).text_color(theme.faint).child(format!("ent remembers that it also signs in on {site}.")));
            form = form.child(block);
        }
        let decline = request.clone();
        let submit = request.id.clone();
        form.child(self.login_footer(
            request,
            vec![
                kit::pill_button(SharedString::from(format!("login-notnow-{}", request.id)), None, "Not now", false, theme)
                    .when(busy, |d| d.opacity(0.45))
                    .on_click(cx.listener(move |this, _, _, cx| this.answer_login(&decline, json!({ "action": "decline" }), cx)))
                    .into_any_element(),
                kit::pill_button(SharedString::from(format!("login-signin-{}", request.id)), Some("lock"), "Sign in", true, theme)
                    .when(busy, |d| d.opacity(0.45))
                    .on_click(cx.listener(move |this, _, _, cx| this.submit_login_form(&submit, cx)))
                    .into_any_element(),
            ],
            theme,
        ))
    }

    fn login_panel(&mut self, request: &LoginRequest, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let site = format::site_name(&request.site);
        let busy = self.requests.busy.contains(&request.id);
        let error = self.requests.errors.get(&request.id).cloned();
        let ghost = |id: String, label: &str, theme: &Theme| kit::pill_button(SharedString::from(id), None, label.to_string(), false, theme).when(busy, |d| d.opacity(0.45));
        match request.state.as_str() {
            "signed_in" => login_settled(LoginOutcome::SignedIn, &request.site, &method_phrase(request), &theme).into_any_element(),
            "credentials" => login_settled(LoginOutcome::Credentials, &request.site, &if request.detail.is_empty() { "Claude signs in with your saved login".into() } else { request.detail.clone() }, &theme).into_any_element(),
            "declined" if !request.failure.is_empty() => login_settled(LoginOutcome::Failed, &request.site, &request.failure, &theme).into_any_element(),
            "declined" => login_settled(LoginOutcome::Declined, &request.site, "", &theme).into_any_element(),
            "failed" => {
                let mut card = kit::card(&theme).child(kit::card_head("alert", "That sign-in didn’t work", site.clone(), theme.danger, &theme));
                if !request.detail.is_empty() {
                    card = card.child(kit::detail(request.detail.clone(), &theme));
                }
                if request.problem == "full_disk_access" {
                    let app = if request.app.is_empty() { "your terminal app".to_string() } else { request.app.clone() };
                    let rerun = if request.terminals.is_empty() {
                        format!("Run ent signin {} again. This stays open.", request.id)
                    } else {
                        format!("Run ent claude -c and pick {} again. This stays open.", if request.browser.is_empty() { "Safari" } else { &request.browser })
                    };
                    card = card.child(
                        div()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .text_size(px(12.5))
                            .text_color(theme.muted)
                            .child("1. Open System Settings → Privacy & Security → Full Disk Access.")
                            .child(format!("2. Turn on {app}, then quit and reopen it."))
                            .child(format!("3. {rerun}"))
                            .child(div().text_color(theme.faint).child(format!("Anything run in {app} can then read all your files."))),
                    );
                }
                if self.requests.after_failure.contains(&request.id) {
                    card = card.child(self.password_form(request, &theme, cx)).when_some(error, |d, e| d.child(kit::error_text(e, &theme))).child(self.other_routes(request, &theme, cx));
                    return card.into_any_element();
                }
                let id = request.id.clone();
                let fields = request_fields(request);
                let mut routes = div().flex().flex_col().gap_1p5().child(
                    self.route_row(SharedString::from(format!("login-form-{}", request.id)), "key", enter_fields_label(&fields), "Saved encrypted in ent. Claude never sees them".into(), &theme).on_click(cx.listener(move |this, _, _, cx| {
                        this.requests.after_failure.insert(id.clone());
                        this.requests.errors.remove(&id);
                        this.remeasure_cards();
                        cx.notify();
                    })),
                );
                routes = routes.child(self.login_route(request, "here", "monitor", REMOTE_DESKTOP.into(), here_description(&request.site).into(), json!({ "action": "here" }), &theme, cx));
                let browsers = other_browsers(request);
                for browser in &browsers {
                    routes = routes.child(self.login_route(request, &format!("import-{browser}"), "download", format!("Copy from {browser}"), format!("ent on your computer copies only {site}’s cookies"), json!({ "action": "import", "browser": browser }), &theme, cx));
                }
                if browsers.is_empty() && request.terminals.is_empty() {
                    routes = routes.child(self.login_route(request, "import-any", "download", "Copy from another browser".into(), "Any other browser on your computer, with the ent CLI".into(), json!({ "action": "import" }), &theme, cx));
                }
                let (give_up, retry) = (request.clone(), request.clone());
                card.child(routes)
                    .child(self.login_footer(
                        request,
                        vec![
                            ghost(format!("login-giveup-{}", request.id), "Give up", &theme).on_click(cx.listener(move |this, _, _, cx| this.answer_login(&give_up, json!({ "action": "decline" }), cx))).into_any_element(),
                            kit::pill_button(SharedString::from(format!("login-retry-{}", request.id)), Some("restart"), "Try again", true, &theme)
                                .on_click(cx.listener(move |this, _, _, cx| this.answer_login(&retry, json!({ "action": "retry" }), cx)))
                                .into_any_element(),
                        ],
                        &theme,
                    ))
                    .into_any_element()
            }
            "verifying" => {
                let import = request.method == "import";
                let title = if import { "Copying cookies into the sandbox" } else { "Checking that you’re signed in" };
                let detail = if import {
                    if request.detail.is_empty() { format!("Copying {site}’s cookies into the sandbox’s Chrome…") } else { request.detail.clone() }
                } else {
                    format!("Making sure the sandbox’s Chrome is signed in to {site}…")
                };
                kit::card(&theme).child(kit::card_head("clock", title, site, theme.link, &theme)).child(kit::detail(detail, &theme)).into_any_element()
            }
            "importing" => {
                let attached = !request.terminals.is_empty();
                let command = signin_command(request);
                let mut card = kit::card(&theme).child(kit::card_head("download", "Waiting for your computer", site.clone(), theme.link, &theme));
                if attached {
                    let from = if request.browser.is_empty() { String::new() } else { format!(" from {}", request.browser) };
                    card = card.child(kit::detail(format!("ent on your computer is copying {site}’s cookies{from} into the sandbox’s Chrome. Your browser may ask you to allow it."), &theme));
                } else {
                    let copied = command.clone();
                    card = card
                        .child(kit::detail(format!("Run this in a terminal on your computer. It copies only {site}’s cookies from your browser into the sandbox’s Chrome."), &theme))
                        .child(
                            div()
                                .flex()
                                .items_center()
                                .gap_2()
                                .rounded(px(8.))
                                .bg(theme.code_bg)
                                .px_3()
                                .py_1p5()
                                .font_family(MONO_FONT)
                                .text_size(px(12.5))
                                .text_color(theme.text)
                                .child(div().flex_1().min_w_0().child(format!("$ {command}")))
                                .child(kit::pill_button(SharedString::from(format!("login-copy-{}", request.id)), Some("copy"), "Copy", false, &theme).on_click(cx.listener(move |this, _, _, cx| {
                                    cx.write_to_clipboard(ClipboardItem::new_string(copied.clone()));
                                    if let Some(store) = this.store.clone() {
                                        store.update(cx, |store, cx| store.toast("Copied", None, false, cx));
                                    }
                                }))),
                        )
                        .child(div().text_size(px(12.)).text_color(theme.faint).child("No ent CLI yet? Install it first. It signs you in to ent. When it finishes, run the command above."));
                }
                let retry = request.clone();
                card.child(self.login_footer(
                    request,
                    vec![ghost(format!("login-another-{}", request.id), "Choose another way", &theme).on_click(cx.listener(move |this, _, _, cx| this.answer_login(&retry, json!({ "action": "retry" }), cx))).into_any_element()],
                    &theme,
                ))
                .into_any_element()
            }
            "signing_in" => {
                let sandbox_id = request.sandbox_id.clone();
                let (retry, done) = (request.clone(), request.clone());
                kit::card(&theme)
                    .child(kit::card_head("monitor", "Sign in on the remote desktop", site.clone(), theme.link, &theme))
                    .child(kit::detail(format!("{site} is open in the sandbox’s Chrome. Sign in there, on this app’s Desktop view, then come back and press I’m signed in."), &theme))
                    .child(self.login_footer(
                        request,
                        vec![
                            kit::pill_button(SharedString::from(format!("login-desktop-{}", request.id)), Some("monitor"), "Open the desktop", false, &theme)
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    if let Some(store) = this.store.clone() {
                                        let id = sandbox_id.clone();
                                        store.update(cx, |_, cx| cx.emit(StoreEvent::ShowDesktop(id)));
                                    }
                                }))
                                .into_any_element(),
                            ghost(format!("login-another-{}", request.id), "Another way", &theme).on_click(cx.listener(move |this, _, _, cx| this.answer_login(&retry, json!({ "action": "retry" }), cx))).into_any_element(),
                            kit::pill_button(SharedString::from(format!("login-done-{}", request.id)), Some("check"), "I’m signed in", true, &theme)
                                .on_click(cx.listener(move |this, _, _, cx| this.answer_login(&done, json!({ "action": "done" }), cx)))
                                .into_any_element(),
                        ],
                        &theme,
                    ))
                    .into_any_element()
            }
            _ => kit::card(&theme)
                .child(kit::card_head("key", "Claude needs you to sign in", site, theme.link, &theme))
                .when(!request.reason.is_empty(), |d| d.child(kit::reason(request.reason.clone(), &theme)))
                .child(self.password_form(request, &theme, cx))
                .when_some(error, |d, e| d.child(kit::error_text(e, &theme)))
                .child(self.other_routes(request, &theme, cx))
                .into_any_element(),
        }
    }
}

fn secret_settled(request: &SecretRequest, theme: &Theme) -> gpui::Div {
    let name = if request.saved_name.is_empty() { request.name.clone() } else { request.saved_name.clone() };
    let mono = |text: String| kit::strong(text, theme).font_family(MONO_FONT).into_any_element();
    match request.state.as_str() {
        "saved" => kit::done_row(
            "circleCheck",
            theme.success,
            false,
            div()
                .flex()
                .flex_col()
                .child(kit::line(vec![div().child("Saved").into_any_element(), mono(name.clone()), div().child("to Settings → Environment").into_any_element()]))
                .when(request.name != name, |d| d.child(kit::detail(format!("Claude asked for {}", request.name), theme)))
                .when(!request.detail.is_empty(), |d| d.child(kit::detail(request.detail.clone(), theme))),
            theme,
        ),
        "declined" => kit::done_row("x", theme.faint, true, kit::line(vec![div().child("You declined to give").into_any_element(), mono(name)]), theme),
        _ => kit::done_row(
            "clock",
            theme.faint,
            true,
            div()
                .flex()
                .flex_col()
                .child(kit::line(vec![div().child("The request for").into_any_element(), mono(name), div().child("ended").into_any_element()]))
                .when(!request.detail.is_empty(), |d| d.child(kit::detail(request.detail.clone(), theme))),
            theme,
        ),
    }
}

fn login_settled(outcome: LoginOutcome, site: &str, detail: &str, theme: &Theme) -> gpui::Div {
    let site = format::site_name(site);
    match outcome {
        LoginOutcome::Declined => kit::done_row("x", theme.faint, true, kit::line(vec![div().child("You declined to sign in to").into_any_element(), kit::strong(site, theme).into_any_element()]), theme),
        LoginOutcome::Failed => kit::done_row(
            "alert",
            theme.danger,
            false,
            div()
                .flex()
                .flex_col()
                .child(kit::line(vec![div().child("Sign-in to").into_any_element(), kit::strong(site, theme).into_any_element(), div().child("didn’t work").into_any_element()]))
                .when(!detail.is_empty(), |d| d.child(kit::detail(detail.to_string(), theme))),
            theme,
        ),
        LoginOutcome::SignedIn | LoginOutcome::Credentials => {
            let lead = if outcome == LoginOutcome::Credentials { "Login handed to Claude for" } else { "Signed in to" };
            kit::done_row(
                if outcome == LoginOutcome::Credentials { "key" } else { "circleCheck" },
                theme.success,
                false,
                div()
                    .flex()
                    .flex_col()
                    .child(kit::line(vec![div().child(lead).into_any_element(), kit::strong(site, theme).into_any_element()]))
                    .when(!detail.is_empty(), |d| d.child(kit::detail(detail.to_string(), theme))),
                theme,
            )
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn request(id: &str, claude_id: &str, tool_use_id: &str, created_at: &str) -> AppRequest {
        AppRequest {
            id: id.into(),
            sandbox_id: "sb".into(),
            claude_id: claude_id.into(),
            tool_use_id: tool_use_id.into(),
            app_name: "Linear".into(),
            state: "asking".into(),
            created_at: created_at.into(),
            ..Default::default()
        }
    }

    fn at(stamp: &str) -> i64 {
        parse_rfc3339(stamp).unwrap()
    }

    #[test]
    fn shows_a_subagents_connect_request_that_has_no_tool_call_in_the_transcript() {
        let requests = vec![
            request("a", "s1", "sub-tool", "2026-12-18T03:00:00Z"),
            request("b", "s1", "main-tool", "2026-12-18T03:00:00Z"),
            request("c", "s2", "other", "2026-12-18T03:00:00Z"),
            AppRequest { kind: "pay".into(), ..request("d", "s1", "pay-tool", "2026-12-18T03:00:00Z") },
            AppRequest { state: "declined".into(), ..request("e", "s1", "old", "2026-12-18T03:00:00Z") },
        ];
        let carded: HashSet<String> = ["main-tool".to_string()].into();
        let strays = stray_connects(&requests, "sb", "s1", &carded, &mut HashMap::new(), at("2026-12-18T03:05:00Z"));
        assert_eq!(strays.ready.iter().map(|r| r.id.as_str()).collect::<Vec<_>>(), vec!["a"]);
        assert_eq!(strays.next_in_secs, None);
    }

    #[test]
    fn a_pay_request_listed_first_does_not_hide_the_connect_request() {
        let requests = vec![AppRequest { kind: "pay".into(), ..request("pay", "s1", "", "2026-12-18T03:00:00Z") }, request("a", "s1", "sub", "2026-12-18T03:00:00Z")];
        let strays = stray_connects(&requests, "sb", "s1", &HashSet::new(), &mut HashMap::new(), at("2026-12-18T03:01:00Z"));
        assert_eq!(strays.ready.len(), 1);
    }

    #[test]
    fn a_fresh_request_waits_four_seconds_for_its_tool_call_and_an_older_one_shows_at_once() {
        let now = at("2026-12-18T03:00:01Z");
        let mut seen = HashMap::new();
        let requests = vec![request("new", "s1", "t1", "2026-12-18T03:00:00Z"), request("old", "s1", "t2", "2026-12-18T02:50:00Z")];
        let strays = stray_connects(&requests, "sb", "s1", &HashSet::new(), &mut seen, now);
        assert_eq!(strays.ready.iter().map(|r| r.id.as_str()).collect::<Vec<_>>(), vec!["old"]);
        assert_eq!(strays.next_in_secs, Some(3));
        let later = stray_connects(&requests, "sb", "s1", &HashSet::new(), &mut seen, now + 3);
        assert_eq!(later.ready.len(), 2);
        let carded: HashSet<String> = ["t1".to_string()].into();
        assert_eq!(stray_connects(&requests, "sb", "s1", &carded, &mut seen, now + 3).ready.len(), 1);
    }

    #[test]
    fn a_request_from_a_server_clock_ahead_still_waits_only_four_seconds_from_first_sight() {
        let now = at("2026-12-18T03:00:00Z");
        let mut seen = HashMap::new();
        let requests = vec![request("ahead", "s1", "t", "2026-12-18T03:05:00Z")];
        assert_eq!(stray_connects(&requests, "sb", "s1", &HashSet::new(), &mut seen, now).next_in_secs, Some(4));
        assert_eq!(stray_connects(&requests, "sb", "s1", &HashSet::new(), &mut seen, now + 4).ready.len(), 1);
    }

    #[test]
    fn the_hint_stops_promising_that_claude_carries_on_after_it_stopped_waiting() {
        let fresh = request("a", "s1", "t", "2026-12-18T03:00:00Z");
        assert!(claude_still_waiting(&fresh, at("2026-12-18T03:09:00Z")));
        assert!(!claude_still_waiting(&fresh, at("2026-12-18T03:10:00Z")));
        assert!(connect_hint("oauth", "Linear", true).contains("carries on by itself"));
        assert!(connect_hint("oauth", "Linear", false).contains("stopped waiting"));
    }
}
