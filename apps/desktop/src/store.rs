use std::collections::HashSet;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use futures::StreamExt;
use futures::channel::mpsc;
use gpui::{Context, EventEmitter, SharedString, Task};
use serde_json::json;

use crate::api::{
    self, AccessUrl, ApiError, ApiResult, AppRequest, Client, SecretRequest, ListeningPort, LiveEvent, LoginRequest, Me, Routine,
    Run, Sandbox, Session, Size,
};
use crate::settings::Snapshot;
use crate::time::parse_rfc3339;

pub const FIRST_SANDBOX_SIZE: &str = "small";

pub fn first_sandbox_price(sizes: &[api::Size]) -> Option<String> {
    sizes.iter().find(|s| s.name == FIRST_SANDBOX_SIZE).map(|s| s.price.clone()).filter(|p| !p.is_empty())
}

#[derive(Clone, Debug, PartialEq)]
pub enum SessionTarget {
    Running(String),
    Stopped(String),
    Starting(String),
    New,
}

impl SessionTarget {
    pub fn key(&self) -> String {
        match self {
            SessionTarget::Running(id) => format!("running:{id}"),
            SessionTarget::Stopped(id) => format!("stopped:{id}"),
            SessionTarget::Starting(id) => format!("starting:{id}"),
            SessionTarget::New => "new".into(),
        }
    }

    pub fn sandbox_id(&self) -> Option<&str> {
        match self {
            SessionTarget::Running(id) | SessionTarget::Stopped(id) | SessionTarget::Starting(id) => Some(id),
            SessionTarget::New => None,
        }
    }
}

pub fn session_targets(sandboxes: &[Sandbox]) -> Vec<(SessionTarget, String)> {
    let mut targets: Vec<(SessionTarget, String)> = Vec::new();
    for sandbox in sandboxes.iter().filter(|s| s.running() && !s.worker_offline) {
        targets.push((SessionTarget::Running(sandbox.id.clone()), sandbox.name.clone()));
    }
    for sandbox in sandboxes.iter().filter(|s| matches!(s.state.as_str(), "pending" | "creating" | "starting")) {
        targets.push((SessionTarget::Starting(sandbox.id.clone()), format!("{} (starting)", sandbox.name)));
    }
    for sandbox in sandboxes.iter().filter(|s| s.state == "stopped") {
        targets.push((SessionTarget::Stopped(sandbox.id.clone()), format!("{} (stopped)", sandbox.name)));
    }
    if sandboxes.is_empty() {
        targets.push((SessionTarget::New, format!("New {FIRST_SANDBOX_SIZE} sandbox")));
    }
    targets
}

#[derive(Clone, Debug)]
pub struct SessionRequest {
    pub target: SessionTarget,
    pub prompt: String,
    pub model: String,
    pub cwd: String,
    pub files: Vec<std::path::PathBuf>,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Link {
    Idle,
    Connecting,
    Live,
    Retrying { attempt: u32, error: String },
}

#[derive(Clone)]
pub struct Toast {
    pub id: u64,
    pub title: SharedString,
    pub detail: Option<SharedString>,
    pub error: bool,
    pub link: Option<crate::api::ServerLink>,
}

impl Toast {
    pub fn failure_of(&self, titles: &[String]) -> bool {
        self.error && titles.iter().any(|title| title.as_str() == self.title.as_ref())
    }
}

#[derive(Clone, PartialEq)]
pub enum UpdateState {
    Idle,
    Ready,
    Available(String),
}

pub enum StoreEvent {
    Unauthorized,
    SessionStarted(Session),
    ShowDesktop(String),
    SessionFailed(String),
    OpenSandbox(String),
    OpenSession(String, String),
    OpenRoutine(String),
    SettingsChanged,
}

enum Feed {
    Hello,
    Event(Box<LiveEvent>),
    Down { attempt: u32, error: String },
    Unauthorized,
}

pub struct Store {
    pub client: Option<Client>,
    pub server: String,
    pub me: Option<Me>,
    pub sandboxes: Vec<Sandbox>,
    pub shared_sandboxes: Vec<Sandbox>,
    pub sessions: Vec<Session>,
    pub routines: Vec<Routine>,
    pub logins: Vec<LoginRequest>,
    pub app_requests: Vec<AppRequest>,
    pub secret_requests: Vec<SecretRequest>,
    pub settings_links: Vec<api::ServerLink>,
    pub ext_pages: Vec<api::PageRef>,
    pub sizes: Vec<Size>,
    pub templates: Vec<crate::api::Template>,
    pub templates_loaded: bool,
    pub stats: std::collections::HashMap<String, crate::api::Stats>,
    pub usage: std::collections::HashMap<String, Vec<crate::api::UsageSample>>,
    stats_boot: std::collections::HashMap<String, Option<String>>,
    pub env: Vec<crate::api::EnvVar>,
    pub accounts: Vec<crate::api::ClaudeAccount>,
    pub integrations: Option<crate::api::Integrations>,
    remembered_session_model: Option<String>,
    pub settings_loaded: bool,
    pub listening: std::collections::HashMap<String, Vec<ListeningPort>>,
    pub messages: std::collections::HashMap<String, Vec<crate::api::QueuedMessage>>,
    pub message_busy: HashSet<String>,
    pub dismissed_messages: HashSet<String>,
    pub loaded: bool,
    pub routines_loaded: bool,
    pub load_error: Option<String>,
    pub fixed_sizes: bool,
    pub tcp_host: String,
    pub link: Link,
    pub toast: Option<Toast>,
    pub revision: u64,
    pub busy: HashSet<String>,
    opens: std::collections::HashMap<(String, String), i64>,
    pub update: UpdateState,
    update_task: Option<Task<()>>,
    needs_resync: bool,
    toast_seq: u64,
    starting_runs: std::collections::HashMap<String, (String, std::time::Instant)>,
    stream_stop: Option<Arc<AtomicBool>>,
    session_refresh: HashSet<String>,
    session_refresh_task: Option<Task<()>>,
    snapshot_task: Option<Task<()>>,
    toast_task: Option<Task<()>>,
    events_task: Option<Task<()>>,
    reload_retry: Option<Task<()>>,
}

impl EventEmitter<StoreEvent> for Store {}

pub const USAGE_SECONDS: f64 = 3600.;
const RELOAD_RETRY_AFTER: Duration = Duration::from_secs(5);

pub const MY_SANDBOXES_PATH: &str = "/api/v1/sandboxes?scope=mine";
pub const SHARED_SANDBOXES_PATH: &str = "/api/v1/sandboxes?scope=shared";
pub const MY_SESSIONS_PATH: &str = "/api/v1/sessions?scope=mine";

pub fn sort_sessions(sessions: &mut [Session]) {
    sessions.sort_by_cached_key(|s| std::cmp::Reverse(parse_rfc3339(&s.updated_at).unwrap_or_default()));
}

impl Store {
    pub fn new(snapshot: Snapshot) -> Self {
        let sandboxes: Vec<Sandbox> = snapshot.sandboxes.into_iter().filter(|s| s.owned_by(snapshot.me.as_ref())).collect();
        let sessions: Vec<Session> = snapshot.sessions.into_iter().filter(|s| sandboxes.iter().any(|sb| sb.id == s.sandbox_id)).collect();
        Self {
            client: None,
            server: snapshot.server,
            me: snapshot.me,
            sandboxes,
            shared_sandboxes: Vec::new(),
            sessions,
            routines: snapshot.routines,
            remembered_session_model: snapshot.session_model,
            logins: Vec::new(),
            app_requests: Vec::new(),
            secret_requests: Vec::new(),
            settings_links: Vec::new(),
            ext_pages: Vec::new(),
            sizes: Vec::new(),
            templates: Vec::new(),
            templates_loaded: false,
            stats: Default::default(),
            usage: Default::default(),
            stats_boot: Default::default(),
            env: Vec::new(),
            accounts: Vec::new(),
            integrations: None,
            settings_loaded: false,
            listening: Default::default(),
            messages: Default::default(),
            message_busy: HashSet::new(),
            dismissed_messages: HashSet::new(),
            loaded: false,
            routines_loaded: false,
            load_error: None,
            fixed_sizes: false,
            tcp_host: String::new(),
            link: Link::Idle,
            toast: None,
            revision: 0,
            opens: std::collections::HashMap::new(),
            busy: HashSet::new(),
            update: UpdateState::Idle,
            update_task: None,
            needs_resync: false,
            toast_seq: 0,
            starting_runs: std::collections::HashMap::new(),
            stream_stop: None,
            session_refresh: HashSet::new(),
            session_refresh_task: None,
            snapshot_task: None,
            toast_task: None,
            events_task: None,
            reload_retry: None,
        }
    }

    pub fn has_cached_data(&self) -> bool {
        !self.sandboxes.is_empty()
    }

    pub fn connect(&mut self, client: Client, cx: &mut Context<Self>) {
        if self.server != client.base.as_ref() {
            self.sandboxes.clear();
            self.shared_sandboxes.clear();
            self.sessions.clear();
            self.routines.clear();
            self.me = None;
        }
        self.server = client.base.to_string();
        self.client = Some(client);
        self.link = Link::Connecting;
        self.reload(cx);
        self.start_events(cx);
        self.start_update_checks(cx);
        cx.notify();
    }

    fn start_update_checks(&mut self, cx: &mut Context<Self>) {
        if !crate::updater::enabled() || self.update_task.is_some() {
            return;
        }
        self.update_task = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(8)).await;
            loop {
                let Ok(check) = this.update(cx, |this, cx| this.check_for_update(false, cx)) else { return };
                check.await;
                cx.background_executor().timer(Duration::from_secs(6 * 3600)).await;
            }
        }));
    }

    pub fn check_for_update(&mut self, manual: bool, cx: &mut Context<Self>) -> Task<()> {
        if self.update == UpdateState::Ready {
            if manual && self.update == UpdateState::Ready {
                self.toast("An update is ready", Some("Restart ent to use it.".into()), false, cx);
            }
            return Task::ready(());
        }
        let work = cx.background_executor().spawn(async move { crate::updater::check_and_install() });
        cx.spawn(async move |this, cx| {
            let result = work.await;
            this.update(cx, |this, cx| {
                match result {
                    Ok(crate::updater::Outcome::Installed) => {
                        this.update = UpdateState::Ready;
                        this.toast("Update installed", Some(format!("Restart ent to use the new version. You are on {} until then.", crate::updater::BUILD)), false, cx);
                    }
                    Ok(crate::updater::Outcome::Available(url)) => {
                        this.update = UpdateState::Available(url);
                        if manual {
                            this.toast("A new version is available", Some("Download it from the sidebar.".into()), false, cx);
                        }
                    }
                    Ok(crate::updater::Outcome::UpToDate) => {
                        if manual {
                            this.toast("ent is up to date", Some(format!("You are on {}.", crate::updater::version_label())), false, cx);
                        }
                    }
                    Err(error) => {
                        if manual {
                            this.toast("Could not check for updates", Some(error), true, cx);
                        }
                    }
                }
                cx.notify();
            })
            .ok();
        })
    }

    pub fn disconnect(&mut self, cx: &mut Context<Self>) {
        if let Some(stop) = self.stream_stop.take() {
            stop.store(true, Ordering::Relaxed);
        }
        self.events_task = None;
        self.reload_retry = None;
        self.client = None;
        self.me = None;
        self.sandboxes.clear();
        self.shared_sandboxes.clear();
        self.sessions.clear();
        self.routines.clear();
        self.logins.clear();
        self.app_requests.clear();
        self.secret_requests.clear();
        self.settings_links.clear();
        self.ext_pages.clear();
        self.loaded = false;
        self.routines_loaded = false;
        self.link = Link::Idle;
        Snapshot::clear();
        cx.notify();
    }

    pub fn call<T, F>(&self, cx: &mut Context<Self>, f: F) -> Task<ApiResult<T>>
    where
        F: FnOnce(&Client) -> ApiResult<T> + Send + 'static,
        T: Send + 'static,
    {
        let client = self.client.clone();
        cx.background_executor().spawn(async move {
            match client {
                Some(client) => f(&client),
                None => Err(ApiError { status: 401, message: "You are signed out".into(), link: None, fits: None }),
            }
        })
    }

    pub fn act<T, F, G>(&mut self, cx: &mut Context<Self>, what: &'static str, f: F, done: G)
    where
        F: FnOnce(&Client) -> ApiResult<T> + Send + 'static,
        T: Send + 'static,
        G: FnOnce(&mut Self, T, &mut Context<Self>) + 'static,
    {
        let task = self.call(cx, f);
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| match result {
                Ok(value) => done(this, value, cx),
                Err(error) => this.fail(what, error, cx),
            })
            .ok();
        })
        .detach();
    }

    fn power<T, F, G>(&mut self, cx: &mut Context<Self>, id: &str, action: &str, f: F, done: G)
    where
        F: FnOnce(&Client) -> ApiResult<T> + Send + 'static,
        T: Send + 'static,
        G: FnOnce(&mut Self, T, &mut Context<Self>) + 'static,
    {
        let name = self.sandbox(id).map(|s| s.name.clone()).unwrap_or_else(|| "the sandbox".into());
        let what = format!("Could not {action} {name}");
        let task = self.call(cx, f);
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| match result {
                Ok(value) => done(this, value, cx),
                Err(mut error) => {
                    error.message = crate::parts::as_sentence(&error.message);
                    this.fail(&what, error, cx)
                }
            })
            .ok();
        })
        .detach();
    }

    pub fn fail(&mut self, what: &str, error: ApiError, cx: &mut Context<Self>) {
        if error.unauthorized() {
            cx.emit(StoreEvent::Unauthorized);
            return;
        }
        self.show_toast(what.to_string(), Some(error.message), true, error.link, cx);
    }

    pub fn toast(&mut self, title: impl Into<SharedString>, detail: Option<String>, error: bool, cx: &mut Context<Self>) {
        self.show_toast(title, detail, error, None, cx);
    }

    fn show_toast(&mut self, title: impl Into<SharedString>, detail: Option<String>, error: bool, link: Option<crate::api::ServerLink>, cx: &mut Context<Self>) {
        self.toast_seq += 1;
        let id = self.toast_seq;
        let wait = if link.is_some() { 15 } else if error { 7 } else { 3 };
        self.toast = Some(Toast { id, title: title.into(), detail: detail.map(Into::into), error, link });
        self.toast_task = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(wait)).await;
            this.update(cx, |this, cx| {
                if this.toast.as_ref().is_some_and(|t| t.id == id) {
                    this.toast = None;
                    cx.notify();
                }
            })
            .ok();
        }));
        cx.notify();
    }

    pub fn dismiss_error_toasts(&mut self, titles: &[String], cx: &mut Context<Self>) {
        if self.toast.as_ref().is_some_and(|toast| toast.failure_of(titles)) {
            self.toast = None;
            cx.notify();
        }
    }

    pub fn dismiss_toast(&mut self, cx: &mut Context<Self>) {
        if self.toast.take().is_some() {
            cx.notify();
        }
    }

    pub fn session_model(&self) -> Option<String> {
        self.integrations.as_ref().map(|i| i.session_model.model.clone()).or_else(|| self.remembered_session_model.clone())
    }

    fn changed(&mut self, cx: &mut Context<Self>) {
        self.revision += 1;
        cx.notify();
        if self.snapshot_task.is_none() {
            self.snapshot_task = Some(cx.spawn(async move |this, cx| {
                cx.background_executor().timer(Duration::from_secs(2)).await;
                this.update(cx, |this, _| {
                    this.snapshot_task = None;
                    Snapshot {
                        server: this.server.clone(),
                        me: this.me.clone(),
                        sandboxes: this.sandboxes.clone(),
                        sessions: this.sessions.clone(),
                        routines: this.routines.clone(),
                        session_model: this.session_model(),
                    }
                    .save();
                })
                .ok();
            }));
        }
    }

    fn retry_reload(&mut self, cx: &mut Context<Self>) {
        if self.reload_retry.is_some() || self.client.is_none() {
            return;
        }
        self.reload_retry = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(RELOAD_RETRY_AFTER).await;
            this.update(cx, |this, cx| {
                this.reload_retry = None;
                if this.load_error.is_some() && this.client.is_some() {
                    this.reload(cx);
                }
            })
            .ok();
        }));
    }

    pub fn reload(&mut self, cx: &mut Context<Self>) {
        let load = self.call(cx, |c| {
            std::thread::scope(|scope| {
                let me = scope.spawn(|| c.get::<Me>("/api/v1/me"));
                let sandboxes = scope.spawn(|| c.get::<Vec<Sandbox>>(MY_SANDBOXES_PATH));
                let shared = scope.spawn(|| c.get::<Vec<Sandbox>>(SHARED_SANDBOXES_PATH).unwrap_or_default());
                let sessions = scope.spawn(|| c.get::<Vec<Session>>(MY_SESSIONS_PATH));
                let sizes = scope.spawn(|| c.get::<Vec<Size>>("/api/v1/sizes").unwrap_or_default());
                let me = me.join().unwrap_or_else(|_| Err(panic_error()));
                let sandboxes = sandboxes.join().unwrap_or_else(|_| Err(panic_error()));
                let shared = shared.join().unwrap_or_default();
                let sessions = sessions.join().unwrap_or_else(|_| Err(panic_error()));
                let sizes = sizes.join().unwrap_or_default();
                Ok((me?, sandboxes?, shared, sessions?, sizes))
            })
        });
        cx.spawn(async move |this, cx| {
            let result = load.await;
            this.update(cx, |this, cx| match result {
                Ok((me, mut sandboxes, mut shared, mut sessions, sizes)) => {
                    sandboxes.retain(|s| s.access.is_empty());
                    sandboxes.sort_by(|a, b| a.name.cmp(&b.name));
                    shared.retain(|s| !sandboxes.iter().any(|own| own.id == s.id));
                    shared.sort_by(|a, b| a.name.cmp(&b.name));
                    let own: HashSet<&str> = sandboxes.iter().map(|s| s.id.as_str()).collect();
                    sessions.retain(|s| own.contains(s.sandbox_id.as_str()));
                    sort_sessions(&mut sessions);
                    let silent: Vec<String> = sandboxes.iter().filter(|s| s.running() && !sessions.iter().any(|session| session.sandbox_id == s.id)).map(|s| s.id.clone()).collect();
                    this.me = Some(me);
                    this.sandboxes = sandboxes;
                    this.shared_sandboxes = shared;
                    this.sessions = sessions;
                    this.sizes = sizes;
                    this.loaded = true;
                    this.load_error = None;
                    for id in silent {
                        this.refresh_sessions(&id, cx);
                    }
                    this.load_logins(cx);
                    this.load_app_requests(cx);
                    this.load_secret_requests(cx);
                    this.changed(cx);
                }
                Err(error) if error.unauthorized() => cx.emit(StoreEvent::Unauthorized),
                Err(error) => {
                    this.load_error = Some(error.message);
                    this.retry_reload(cx);
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
        self.load_routines(cx);
        self.load_status(cx);
        self.load_integrations(cx);
    }

    pub fn load_integrations(&mut self, cx: &mut Context<Self>) {
        let task = self.call(cx, |c| c.get::<crate::api::Integrations>("/api/v1/integrations"));
        cx.spawn(async move |this, cx| {
            if let Ok(integrations) = task.await {
                this.update(cx, |this, cx| {
                    this.integrations = Some(integrations);
                    this.changed(cx);
                })
                .ok();
            }
        })
        .detach();
    }

    pub fn load_templates(&mut self, cx: &mut Context<Self>) {
        self.act(cx, "Could not load templates", |c| c.get::<Vec<crate::api::Template>>("/api/v1/templates"), |this, templates, cx| {
            this.templates = templates;
            this.templates_loaded = true;
            this.changed(cx);
        });
    }

    pub fn stats_from_this_boot(&self, sandbox: &Sandbox) -> bool {
        self.stats_boot.get(&sandbox.id).is_some_and(|boot| *boot == sandbox.started_at)
    }

    pub fn record_stats(&mut self, id: String, stats: crate::api::Stats) {
        let boot = self.any_sandbox(&id).and_then(|s| s.started_at.clone());
        if self.stats_boot.get(&id).is_some_and(|known| *known != boot) {
            self.usage.remove(&id);
        }
        self.stats_boot.insert(id.clone(), boot);
        self.stats.insert(id, stats);
    }

    pub fn load_stats(&mut self, ids: Vec<String>, cx: &mut Context<Self>) {
        if ids.is_empty() {
            return;
        }
        let now = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_secs_f64()).unwrap_or_default();
        let requests: Vec<(String, i64)> = ids
            .into_iter()
            .map(|id| {
                let same_boot = self.any_sandbox(&id).is_some_and(|sandbox| self.stats_from_this_boot(sandbox));
                let from = self.usage.get(&id).filter(|_| same_boot).and_then(|u| u.last()).map(|s| s.t).unwrap_or(now - USAGE_SECONDS);
                (id, from as i64)
            })
            .collect();
        let boots: std::collections::HashMap<String, Option<String>> = requests.iter().map(|(id, _)| (id.clone(), self.any_sandbox(id).and_then(|s| s.started_at.clone()))).collect();
        let task = self.call(cx, move |c| {
            Ok(std::thread::scope(|scope| {
                let handles: Vec<_> = requests
                    .iter()
                    .map(|(id, from)| scope.spawn(move || (id.clone(), c.get::<crate::api::Stats>(&format!("{}/stats?usageFrom={from}", api::sandbox_path(id))))))
                    .collect();
                handles.into_iter().filter_map(|h| h.join().ok()).collect::<Vec<_>>()
            }))
        });
        cx.spawn(async move |this, cx| {
            let results = task.await.unwrap_or_default();
            this.update(cx, |this, cx| {
                for (id, stats) in results {
                    let boot = this.any_sandbox(&id).and_then(|s| s.started_at.clone());
                    if boots.get(&id) != Some(&boot) {
                        continue;
                    }
                    if let Ok(mut stats) = stats {
                        if this.stats_boot.get(&id).is_some_and(|known| *known != boot) {
                            this.usage.remove(&id);
                        }
                        this.stats_boot.insert(id.clone(), boot);
                        let history = this.usage.entry(id.clone()).or_default();
                        let last = history.last().map(|s| s.t).unwrap_or(f64::NEG_INFINITY);
                        history.extend(std::mem::take(&mut stats.usage).into_iter().filter(|s| s.t > last));
                        history.retain(|s| s.t >= now - USAGE_SECONDS);
                        this.stats.insert(id, stats);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub fn load_settings(&mut self, cx: &mut Context<Self>) {
        let task = self.call(cx, |c| {
            std::thread::scope(|scope| {
                let env = scope.spawn(|| c.get::<Vec<crate::api::EnvVar>>("/api/v1/env").unwrap_or_default());
                let accounts = scope.spawn(|| c.get::<Vec<crate::api::ClaudeAccount>>("/api/v1/integrations/claude/accounts").unwrap_or_default());
                let integrations = scope.spawn(|| c.get::<crate::api::Integrations>("/api/v1/integrations").ok());
                let me = scope.spawn(|| c.get::<Me>("/api/v1/me").ok());
                let status = scope.spawn(|| c.get::<api::SignedInStatus>("/api/v1/status").unwrap_or_default());
                Ok((env.join().unwrap_or_default(), accounts.join().unwrap_or_default(), integrations.join().ok().flatten(), me.join().ok().flatten(), status.join().unwrap_or_default()))
            })
        });
        cx.spawn(async move |this, cx| {
            if let Ok((env, accounts, integrations, me, status)) = task.await {
                this.update(cx, |this, cx| {
                    this.apply_status(status);
                    this.env = env;
                    this.accounts = accounts;
                    this.integrations = integrations;
                    if this.integrations.is_some() {
                        this.changed(cx);
                    }
                    if me.is_some() {
                        this.me = me;
                    }
                    this.settings_loaded = true;
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    fn apply_status(&mut self, status: api::SignedInStatus) {
        self.settings_links = status.settings_links.into_iter().filter(api::ServerLink::web).collect();
        self.ext_pages = api::settings_pages(status.pages);
        self.fixed_sizes = status.fixed_sizes;
        self.tcp_host = status.tcp_host;
    }

    pub fn load_status(&mut self, cx: &mut Context<Self>) {
        let task = self.call(cx, |c| c.get::<api::SignedInStatus>("/api/v1/status"));
        cx.spawn(async move |this, cx| {
            if let Ok(status) = task.await {
                this.update(cx, |this, cx| {
                    this.apply_status(status);
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    pub fn restart_sandbox(&mut self, id: String, cx: &mut Context<Self>) {
        self.set_sandbox_state(&id, "starting", cx);
        let path = format!("{}/restart", api::sandbox_path(&id));
        self.power(cx, &id, "restart", move |c| c.post::<serde_json::Value>(&path, json!({})), |this, _, cx| {
            this.toast("Restarting the sandbox", None, false, cx);
        });
    }

    pub fn fork_sandbox(&mut self, id: String, name: String, cx: &mut Context<Self>, done: impl FnOnce(&mut Self, Sandbox, &mut Context<Self>) + 'static) {
        let path = format!("{}/fork", api::sandbox_path(&id));
        let body = if name.trim().is_empty() { json!({}) } else { json!({ "name": name.trim() }) };
        self.act(cx, "Could not fork the sandbox", move |c| c.post::<Sandbox>(&path, body), move |this, sandbox, cx| {
            this.toast(format!("Forking into {}", sandbox.name), Some("It starts with a copy of the disk.".into()), false, cx);
            this.upsert_sandbox(sandbox.clone(), cx);
            done(this, sandbox, cx);
        });
    }

    pub fn delete_sandbox(&mut self, id: String, cx: &mut Context<Self>) {
        self.set_sandbox_state(&id, "deleting", cx);
        let path = api::sandbox_path(&id);
        self.power(cx, &id.clone(), "delete", move |c| c.delete(&path), move |this, _, cx| {
            this.sandboxes.retain(|s| s.id != id);
            this.sessions.retain(|s| s.sandbox_id != id);
            this.toast("Sandbox deleted", None, false, cx);
            this.changed(cx);
        });
    }

    pub fn save_template(&mut self, sandbox_id: String, sandbox_name: String, name: String, setup: String, cx: &mut Context<Self>) {
        self.act(cx, "Could not save the template", move |c| c.post::<crate::api::Template>("/api/v1/templates", json!({ "name": name.trim(), "sandbox": sandbox_id, "setup": setup.trim() })), move |this, template, cx| {
            this.toast(format!("Saving {} v{}", template.name, template.version + 1), Some(format!("Copying the disk of {sandbox_name}. The template is ready in a minute or two.")), false, cx);
            this.templates.retain(|t| t.id != template.id);
            this.templates.push(template);
            this.changed(cx);
        });
    }

    pub fn create_from_template(&mut self, template: String, name: String, cx: &mut Context<Self>, done: impl FnOnce(&mut Self, Sandbox, &mut Context<Self>) + 'static) {
        let mut body = serde_json::Map::new();
        body.insert("from".into(), json!(template));
        if !name.trim().is_empty() {
            body.insert("name".into(), json!(name.trim()));
        }
        self.act(cx, "Could not create the sandbox", move |c| c.post::<Sandbox>("/api/v1/sandboxes", serde_json::Value::Object(body)), move |this, sandbox, cx| {
            this.toast(format!("Creating {}", sandbox.name), None, false, cx);
            this.upsert_sandbox(sandbox.clone(), cx);
            done(this, sandbox, cx);
        });
    }

    pub fn load_routines(&mut self, cx: &mut Context<Self>) {
        self.act(cx, "Could not load routines", |c| c.get::<Vec<Routine>>("/api/v1/routines"), |this, routines, cx| {
            this.routines = routines;
            this.routines_loaded = true;
            this.changed(cx);
        });
    }

    fn load_logins(&mut self, cx: &mut Context<Self>) {
        let ids: Vec<String> = self.sandboxes.iter().filter(|s| s.running()).map(|s| s.id.clone()).collect();
        let task = self.call(cx, move |c| {
            let found: Vec<LoginRequest> = std::thread::scope(|scope| {
                let handles: Vec<_> = ids
                    .iter()
                    .map(|id| scope.spawn(move || c.get::<Vec<LoginRequest>>(&format!("{}/login-requests", api::sandbox_path(id))).unwrap_or_default()))
                    .collect();
                handles.into_iter().flat_map(|h| h.join().unwrap_or_default()).collect()
            });
            Ok(found)
        });
        cx.spawn(async move |this, cx| {
            if let Ok(found) = task.await {
                this.update(cx, |this, cx| {
                    this.logins = found.into_iter().filter(|l| l.open()).collect();
                    this.changed(cx);
                })
                .ok();
            }
        })
        .detach();
    }

    fn load_sandbox_logins(&mut self, sandbox_id: String, cx: &mut Context<Self>) {
        let path = format!("{}/login-requests", api::sandbox_path(&sandbox_id));
        let task = self.call(cx, move |c| c.get::<Vec<LoginRequest>>(&path));
        cx.spawn(async move |this, cx| {
            if let Ok(found) = task.await {
                this.update(cx, |this, cx| {
                    this.logins.retain(|l| l.sandbox_id != sandbox_id);
                    this.logins.extend(found.into_iter().filter(|l| l.open()));
                    this.changed(cx);
                })
                .ok();
            }
        })
        .detach();
    }

    fn load_secret_requests(&mut self, cx: &mut Context<Self>) {
        let task = self.call(cx, |c| c.get::<Vec<SecretRequest>>("/api/v1/secret-requests"));
        cx.spawn(async move |this, cx| {
            if let Ok(found) = task.await {
                this.update(cx, |this, cx| {
                    this.secret_requests = found.into_iter().filter(|r| r.open()).collect();
                    this.changed(cx);
                })
                .ok();
            }
        })
        .detach();
    }

    fn load_app_requests(&mut self, cx: &mut Context<Self>) {
        let task = self.call(cx, |c| c.get::<Vec<AppRequest>>("/api/v1/apps/requests"));
        cx.spawn(async move |this, cx| {
            if let Ok(found) = task.await {
                this.update(cx, |this, cx| {
                    this.app_requests = found.into_iter().filter(|r| r.open()).collect();
                    this.changed(cx);
                })
                .ok();
            }
        })
        .detach();
    }

    fn start_events(&mut self, cx: &mut Context<Self>) {
        if let Some(stop) = self.stream_stop.take() {
            stop.store(true, Ordering::Relaxed);
        }
        let Some(client) = self.client.clone() else {
            return;
        };
        let stop = Arc::new(AtomicBool::new(false));
        self.stream_stop = Some(stop.clone());
        let (tx, mut rx) = mpsc::unbounded::<Feed>();
        std::thread::Builder::new()
            .name("ent-events".into())
            .spawn(move || {
                let mut attempt = 0u32;
                loop {
                    if stop.load(Ordering::Relaxed) {
                        return;
                    }
                    let mut greeted = false;
                    let result = client.stream("/api/v1/events", &stop, |name, data| match name {
                        "hello" => {
                            greeted = true;
                            let _ = tx.unbounded_send(Feed::Hello);
                        }
                        "ping" => {}
                        _ => {
                            if let Ok(event) = serde_json::from_str::<LiveEvent>(data) {
                                let _ = tx.unbounded_send(Feed::Event(Box::new(event)));
                            }
                        }
                    });
                    if stop.load(Ordering::Relaxed) {
                        return;
                    }
                    let error = match result {
                        Err(error) if error.unauthorized() => {
                            let _ = tx.unbounded_send(Feed::Unauthorized);
                            return;
                        }
                        Err(error) => error.message,
                        Ok(_) => "The connection closed".to_string(),
                    };
                    attempt = if greeted { 1 } else { attempt + 1 };
                    if tx.unbounded_send(Feed::Down { attempt, error }).is_err() {
                        return;
                    }
                    let wait = crate::time::retry_delay(attempt);
                    let until = std::time::Instant::now() + wait;
                    while std::time::Instant::now() < until {
                        if stop.load(Ordering::Relaxed) {
                            return;
                        }
                        std::thread::sleep(Duration::from_millis(100));
                    }
                }
            })
            .ok();
        self.events_task = Some(cx.spawn(async move |this, cx| {
            while let Some(first) = rx.next().await {
                let mut batch = vec![first];
                while let Ok(more) = rx.try_recv() {
                    batch.push(more);
                }
                if this.update(cx, |this, cx| this.apply_feed(batch, cx)).is_err() {
                    break;
                }
            }
        }));
    }

    fn apply_feed(&mut self, batch: Vec<Feed>, cx: &mut Context<Self>) {
        let mut touched = false;
        for feed in batch {
            match feed {
                Feed::Hello => {
                    self.link = Link::Live;
                    if self.needs_resync {
                        self.needs_resync = false;
                        self.reload(cx);
                    }
                    cx.notify();
                }
                Feed::Down { attempt, error } => {
                    self.link = Link::Retrying { attempt, error };
                    self.needs_resync = true;
                    cx.notify();
                }
                Feed::Unauthorized => cx.emit(StoreEvent::Unauthorized),
                Feed::Event(event) => touched |= self.apply_event(*event, cx),
            }
        }
        if touched {
            self.changed(cx);
        }
    }

    fn apply_event(&mut self, event: LiveEvent, cx: &mut Context<Self>) -> bool {
        match event.kind.as_str() {
            "sandbox" => {
                let Some(sandbox) = event.sandbox else { return false };
                if self.me.is_none() {
                    return false;
                }
                if let Some(index) = self.shared_sandboxes.iter().position(|s| s.id == sandbox.id) {
                    let access = self.shared_sandboxes[index].access.clone();
                    let updated = Sandbox { access: if sandbox.access.is_empty() { access } else { sandbox.access.clone() }, ..sandbox };
                    if self.shared_sandboxes[index] == updated {
                        return false;
                    }
                    self.shared_sandboxes[index] = updated;
                    return true;
                }
                if !sandbox.access.is_empty() {
                    self.shared_sandboxes.push(sandbox);
                    self.shared_sandboxes.sort_by(|a, b| a.name.cmp(&b.name));
                    return true;
                }
                if !sandbox.owned_by(self.me.as_ref()) {
                    return false;
                }
                let was_running = self.sandbox(&sandbox.id).map(|s| s.running());
                let now_running = sandbox.running();
                let id = sandbox.id.clone();
                match self.sandboxes.iter_mut().find(|s| s.id == sandbox.id) {
                    Some(existing) if *existing == sandbox => return false,
                    Some(existing) => *existing = sandbox,
                    None => {
                        self.sandboxes.push(sandbox);
                        self.sandboxes.sort_by(|a, b| a.name.cmp(&b.name));
                    }
                }
                if !now_running {
                    self.sessions.retain(|s| s.sandbox_id != id);
                    self.logins.retain(|l| l.sandbox_id != id);
                    self.listening.remove(&id);
                } else if was_running != Some(true) {
                    self.refresh_sessions(&id, cx);
                }
                self.busy.remove(&id);
                true
            }
            "sandbox.revoked" => {
                let before = self.shared_sandboxes.len();
                self.shared_sandboxes.retain(|s| s.id != event.deleted);
                before != self.shared_sandboxes.len()
            }
            "sandbox.deleted" => {
                self.sandboxes.retain(|s| s.id != event.deleted);
                self.shared_sandboxes.retain(|s| s.id != event.deleted);
                self.sessions.retain(|s| s.sandbox_id != event.deleted);
                true
            }
            "sessions" => {
                if self.sandbox(&event.sandbox_id).is_some() {
                    self.refresh_sessions(&event.sandbox_id.clone(), cx);
                }
                false
            }
            "session.deleted" => {
                let before = self.sessions.len();
                self.sessions.retain(|s| !(s.id == event.deleted && s.sandbox_id == event.sandbox_id));
                before != self.sessions.len()
            }
            "routine" => {
                let Some(routine) = event.routine else { return false };
                match self.routines.iter_mut().find(|r| r.id == routine.id) {
                    Some(existing) => *existing = routine,
                    None => self.routines.push(routine),
                }
                true
            }
            "routine.deleted" => {
                self.routines.retain(|r| r.id != event.deleted);
                true
            }
            "template" => {
                let Some(template) = event.template else { return false };
                match self.templates.iter_mut().find(|t| t.id == template.id) {
                    Some(existing) => *existing = template,
                    None => self.templates.push(template),
                }
                true
            }
            "template.deleted" => {
                self.templates.retain(|t| t.id != event.deleted);
                true
            }
            "run" => {
                let Some(run) = event.run else { return false };
                self.notice_run_update(&run, cx);
                self.apply_run(run);
                true
            }
            "login_request" => {
                let Some(request) = event.login_request else { return false };
                if self.sandbox(&request.sandbox_id).is_none() {
                    return false;
                }
                self.logins.retain(|l| l.id != request.id);
                if request.open() {
                    self.logins.push(request);
                }
                true
            }
            "secret_request" => {
                let Some(request) = event.secret_request else { return false };
                self.secret_requests.retain(|r| r.id != request.id);
                if request.open() {
                    self.secret_requests.push(request);
                }
                true
            }
            "app_request" => {
                let Some(request) = event.app_request else { return false };
                self.app_requests.retain(|r| r.id != request.id);
                if request.open() {
                    self.app_requests.push(request);
                }
                true
            }
            "message" => {
                let Some(message) = event.message else { return false };
                self.apply_message(message)
            }
            "settings" => {
                cx.emit(StoreEvent::SettingsChanged);
                false
            }
            "resync" => {
                cx.emit(StoreEvent::SettingsChanged);
                self.reload(cx);
                let open: Vec<(String, String)> = self
                    .messages
                    .keys()
                    .filter_map(|claude_id| self.sessions.iter().find(|s| &s.id == claude_id).map(|s| (s.sandbox_id.clone(), s.id.clone())))
                    .collect();
                for (sandbox_id, session_id) in open {
                    self.load_messages(&sandbox_id, &session_id, cx);
                }
                false
            }
            _ => false,
        }
    }

    fn apply_message(&mut self, message: crate::api::QueuedMessage) -> bool {
        if message.claude_id.is_empty() {
            return false;
        }
        let list = self.messages.entry(message.claude_id.clone()).or_default();
        let found = list.iter().position(|m| m.id == message.id);
        match (found, message.waiting() || message.troubled()) {
            (Some(index), true) if list[index] == message => false,
            (Some(index), true) => {
                list[index] = message;
                true
            }
            (Some(index), false) => {
                list.remove(index);
                true
            }
            (None, true) => {
                list.push(message);
                true
            }
            (None, false) => false,
        }
    }

    pub fn waiting_messages(&self, session_id: &str) -> Vec<crate::api::QueuedMessage> {
        self.messages.get(session_id).map(|list| crate::api::waiting_in_order(list)).unwrap_or_default()
    }

    pub fn load_messages(&mut self, sandbox_id: &str, session_id: &str, cx: &mut Context<Self>) {
        let path = format!("{}/messages", crate::api::session_path(sandbox_id, session_id));
        let session_id = session_id.to_string();
        let task = self.call(cx, move |c| c.get::<Vec<crate::api::QueuedMessage>>(&path));
        cx.spawn(async move |this, cx| {
            let Ok(messages) = task.await else { return };
            this.update(cx, |this, cx| {
                let waiting: Vec<_> = messages.into_iter().filter(|m| m.waiting() || m.troubled()).collect();
                if this.messages.get(&session_id) != Some(&waiting) {
                    this.messages.insert(session_id, waiting);
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
    }

    pub fn troubled_messages(&self, session_id: &str) -> Vec<crate::api::QueuedMessage> {
        self.messages
            .get(session_id)
            .map(|list| list.iter().filter(|m| m.troubled() && !self.dismissed_messages.contains(&m.id)).cloned().collect())
            .unwrap_or_default()
    }

    pub fn resend_message(&mut self, sandbox_id: &str, session_id: &str, message_id: String, cx: &mut Context<Self>) {
        let path = format!("{}/messages/{}/resend", crate::api::session_path(sandbox_id, session_id), crate::api::escape(&message_id));
        self.dismissed_messages.insert(message_id.clone());
        self.message_action(sandbox_id, session_id, message_id, "Could not send it again", move |c| c.post_unit(&path, json!({})), cx);
    }

    pub fn dismiss_message(&mut self, message_id: String, cx: &mut Context<Self>) {
        self.dismissed_messages.insert(message_id);
        cx.notify();
    }

    pub fn open_port_at(&mut self, sandbox_id: String, port: u16, at: String, cx: &mut Context<Self>) {
        let path = format!("{}/ports/{}/url", api::sandbox_path(&sandbox_id), port);
        self.act(cx, "Could not open the preview", move |c| c.post::<AccessUrl>(&path, json!({})), move |_, access, cx| {
            cx.open_url(&crate::store::preview_link_at(&access.url, &at));
        });
    }

    pub fn send_message_now(&mut self, sandbox_id: &str, session_id: &str, message_id: String, cx: &mut Context<Self>) {
        let path = format!("{}/messages/{}/now", crate::api::session_path(sandbox_id, session_id), crate::api::escape(&message_id));
        self.message_action(sandbox_id, session_id, message_id, "Could not send it now", move |c| c.post_unit(&path, json!({})), cx);
    }

    pub fn cancel_message(&mut self, sandbox_id: &str, session_id: &str, message_id: String, cx: &mut Context<Self>) {
        let path = format!("{}/messages/{}", crate::api::session_path(sandbox_id, session_id), crate::api::escape(&message_id));
        self.message_action(sandbox_id, session_id, message_id, "Could not cancel the message", move |c| c.delete(&path).or_else(|error| if error.status == 410 { Ok(()) } else { Err(error) }), cx);
    }

    fn message_action<F>(&mut self, sandbox_id: &str, session_id: &str, message_id: String, what: &'static str, work: F, cx: &mut Context<Self>)
    where
        F: FnOnce(&Client) -> ApiResult<()> + Send + 'static,
    {
        if !self.message_busy.insert(message_id.clone()) {
            return;
        }
        cx.notify();
        let task = self.call(cx, work);
        let (sandbox_id, session_id) = (sandbox_id.to_string(), session_id.to_string());
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.message_busy.remove(&message_id);
                if let Err(error) = result {
                    this.fail(what, error, cx);
                }
                this.load_messages(&sandbox_id, &session_id, cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn apply_run(&mut self, run: Run) {
        if let Some(routine) = self.routines.iter_mut().find(|r| r.id == run.routine_id) {
            let newer = routine.last_run.as_ref().is_none_or(|last| last.id == run.id || last.created_at <= run.created_at);
            if newer {
                routine.last_run = Some(run);
            }
        }
    }

    pub fn announce_run_start(&mut self, run: &Run, label: String, cx: &mut Context<Self>) {
        if run_failed_to_start(run) {
            self.toast(format!("Could not run {label}"), Some(crate::routines_page::upper_first(&run.reason)).filter(|r| !r.is_empty()), true, cx);
            return;
        }
        self.toast(format!("Started {label}"), None, false, cx);
        if run_still_starting(run) {
            self.starting_runs.insert(run.id.clone(), (label, std::time::Instant::now()));
        }
    }

    fn notice_run_update(&mut self, run: &Run, cx: &mut Context<Self>) {
        let Some((_, started_at)) = self.starting_runs.get(&run.id) else { return };
        if started_at.elapsed() > Duration::from_secs(30) {
            self.starting_runs.remove(&run.id);
            return;
        }
        if run_still_starting(run) {
            return;
        }
        let Some((label, _)) = self.starting_runs.remove(&run.id) else { return };
        if run_failed_to_start(run) {
            self.toast(format!("Could not run {label}"), Some(crate::routines_page::upper_first(&run.reason)).filter(|r| !r.is_empty()), true, cx);
        }
    }

    pub fn apply_run_answer(&mut self, run: Run) {
        let known = self.routines.iter().find(|r| r.id == run.routine_id).and_then(|r| r.last_run.as_ref()).is_some_and(|last| last.id == run.id);
        if !known {
            self.apply_run(run);
        }
    }

    pub fn refresh_sessions(&mut self, sandbox_id: &str, cx: &mut Context<Self>) {
        self.session_refresh.insert(sandbox_id.to_string());
        if self.session_refresh_task.is_some() {
            return;
        }
        self.session_refresh_task = Some(cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_millis(200)).await;
            let Ok((ids, task)) = this.update(cx, |this, cx| {
                let ids: Vec<String> = this.session_refresh.drain().collect();
                let fetch_ids = ids.clone();
                let task = this.call(cx, move |c| {
                    Ok(std::thread::scope(|scope| {
                        let handles: Vec<_> = fetch_ids
                            .iter()
                            .map(|id| {
                                scope.spawn(move || (id.clone(), c.get::<Vec<Session>>(&format!("{}/sessions", api::sandbox_path(id)))))
                            })
                            .collect();
                        handles.into_iter().filter_map(|h| h.join().ok()).collect::<Vec<_>>()
                    }))
                });
                (ids, task)
            }) else {
                return;
            };
            let results = task.await.unwrap_or_default();
            this.update(cx, |this, cx| {
                this.session_refresh_task = None;
                let mut changed = false;
                for (id, result) in results {
                    if this.any_sandbox(&id).is_none() {
                        continue;
                    }
                    if let Ok(fresh) = result {
                        let old: Vec<&Session> = this.sessions.iter().filter(|s| s.sandbox_id == id).collect();
                        let same = old.len() == fresh.len() && old.iter().zip(fresh.iter()).all(|(a, b)| *a == b);
                        if !same {
                            this.sessions.retain(|s| s.sandbox_id != id);
                            this.sessions.extend(fresh);
                            changed = true;
                        }
                    }
                }
                let _ = ids;
                if changed {
                    sort_sessions(&mut this.sessions);
                    this.changed(cx);
                }
                let missing: HashSet<String> = this
                    .sessions
                    .iter()
                    .filter(|s| s.running && !s.sign_in.is_empty() && this.login_for_session(s).is_none())
                    .map(|s| s.sandbox_id.clone())
                    .collect();
                for id in missing {
                    this.load_sandbox_logins(id, cx);
                }
                if !this.session_refresh.is_empty() {
                    let pending: Vec<String> = this.session_refresh.drain().collect();
                    for id in pending {
                        this.refresh_sessions(&id, cx);
                    }
                }
            })
            .ok();
        }));
    }

    pub fn sandbox(&self, id: &str) -> Option<&Sandbox> {
        self.sandboxes.iter().find(|s| s.id == id)
    }

    pub fn any_sandbox(&self, id: &str) -> Option<&Sandbox> {
        self.sandbox(id).or_else(|| self.shared_sandboxes.iter().find(|s| s.id == id))
    }

    pub fn session(&self, sandbox_id: &str, session_id: &str) -> Option<&Session> {
        self.sessions.iter().find(|s| s.id == session_id && s.sandbox_id == sandbox_id)
    }

    pub fn login_for_session(&self, session: &Session) -> Option<&LoginRequest> {
        self.logins
            .iter()
            .find(|l| l.sandbox_id == session.sandbox_id && (l.claude_id == session.id || l.claude_id.is_empty()))
    }

    pub fn secret_request_for_session(&self, session: &Session) -> Option<&SecretRequest> {
        self.secret_requests.iter().find(|r| r.sandbox_id == session.sandbox_id && r.claude_id == session.id)
    }

    pub fn opened_at(&self, session: &Session) -> i64 {
        let remote = parse_rfc3339(&session.opened_at).map(|at| at * 1000).unwrap_or(0);
        let local = self.opens.get(&(session.sandbox_id.clone(), session.id.clone())).copied().unwrap_or(0);
        remote.max(local)
    }

    pub fn recent_sessions(&self) -> Vec<&Session> {
        let mut list: Vec<&Session> = self.sessions.iter().filter(|s| !s.archived).collect();
        list.sort_by_cached_key(|s| std::cmp::Reverse((self.opened_at(s), parse_rfc3339(&s.updated_at).unwrap_or_default())));
        list
    }

    pub fn mark_opened(&mut self, sandbox_id: &str, session_id: &str, cx: &mut Context<Self>) {
        let now = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_millis() as i64).unwrap_or_default();
        self.opens.insert((sandbox_id.to_string(), session_id.to_string()), now);
        if let Some(session) = self.sessions.iter_mut().find(|s| s.sandbox_id == sandbox_id && s.id == session_id) {
            session.unread = false;
        }
        let path = format!("{}/sessions/{}/read", api::sandbox_path(sandbox_id), api::escape(session_id));
        self.call(cx, move |c| c.post_unit(&path, json!({ "opened": true }))).detach();
        self.changed(cx);
    }

    pub fn mark_seen(&mut self, sandbox_id: &str, session_id: &str, cx: &mut Context<Self>) {
        let Some(session) = self.sessions.iter_mut().find(|s| s.sandbox_id == sandbox_id && s.id == session_id && s.unread) else { return };
        session.unread = false;
        let path = format!("{}/sessions/{}/read", api::sandbox_path(sandbox_id), api::escape(session_id));
        self.call(cx, move |c| c.post_unit(&path, json!({}))).detach();
        self.changed(cx);
    }

    pub fn needs_you(&self) -> Vec<&Session> {
        self.sessions
            .iter()
            .filter(|s| !s.archived && self.session_needs_you(s))
            .collect()
    }

    pub fn session_needs_you(&self, s: &Session) -> bool {
        let asks = |sandbox_id: &str, claude_id: &str| sandbox_id == s.sandbox_id && claude_id == s.id;
        s.needs_you()
            || (s.running && (self.app_requests.iter().any(|r| asks(&r.sandbox_id, &r.claude_id)) || self.secret_requests.iter().any(|r| asks(&r.sandbox_id, &r.claude_id))))
    }

    pub fn attention_count_at(&self, current: Option<&crate::inbox::Key>) -> usize {
        crate::inbox::inbox(self, current).attention + crate::inbox::orphan_logins(self).len()
    }

    pub fn interrupt_session(&mut self, sandbox_id: String, session_id: String, cx: &mut Context<Self>) {
        let path = format!("{}/interrupt", api::session_path(&sandbox_id, &session_id));
        if let Some(session) = self.sessions.iter_mut().find(|s| s.sandbox_id == sandbox_id && s.id == session_id) {
            session.working = false;
            session.waiting = false;
        }
        self.changed(cx);
        self.act(cx, "Could not stop Claude", move |c| c.post_unit(&path, json!({})), move |this, _, cx| {
            this.toast("Claude stopped", None, false, cx);
            this.refresh_sessions(&sandbox_id, cx);
        });
    }

    pub fn delete_session(&mut self, sandbox_id: String, session_id: String, cx: &mut Context<Self>) {
        let path = api::session_path(&sandbox_id, &session_id);
        self.sessions.retain(|s| !(s.sandbox_id == sandbox_id && s.id == session_id));
        self.changed(cx);
        self.act(cx, "Could not delete the session", move |c| api::already_gone_is_done(c.delete(&path)), move |this, _, cx| {
            this.toast("Session deleted", None, false, cx);
            this.refresh_sessions(&sandbox_id, cx);
        });
    }

    pub fn mark_all_read(&mut self, cx: &mut Context<Self>) {
        let unread: Vec<(String, String, String)> = self
            .sessions
            .iter()
            .filter(|s| crate::inbox::is_unread(self, s))
            .map(|s| (s.sandbox_id.clone(), s.id.clone(), s.last_reply_at.clone()))
            .collect();
        for session in self.sessions.iter_mut() {
            if unread.iter().any(|(a, b, _)| *a == session.sandbox_id && *b == session.id) {
                session.unread = false;
            }
        }
        self.changed(cx);
        let tasks: Vec<_> = unread
            .into_iter()
            .map(|(sandbox_id, session_id, through)| {
                let path = format!("{}/read", api::session_path(&sandbox_id, &session_id));
                let body = if through.is_empty() { json!({}) } else { json!({ "through": through }) };
                (sandbox_id, session_id, self.call(cx, move |c| c.post_unit(&path, body)))
            })
            .collect();
        cx.spawn(async move |this, cx| {
            let mut failed: Vec<(String, String)> = Vec::new();
            let mut first: Option<ApiError> = None;
            for (sandbox_id, session_id, task) in tasks {
                if let Err(error) = task.await {
                    failed.push((sandbox_id, session_id));
                    first.get_or_insert(error);
                }
            }
            let Some(first) = first else { return };
            if first.unauthorized() {
                return;
            }
            this.update(cx, |this, cx| {
                for session in this.sessions.iter_mut() {
                    if failed.iter().any(|(a, b)| *a == session.sandbox_id && *b == session.id) {
                        session.unread = true;
                    }
                }
                this.changed(cx);
                let title = if failed.len() == 1 { "Could not mark a session read".to_string() } else { format!("Could not mark {} sessions read", failed.len()) };
                this.toast(title, Some(first.message), true, cx);
            })
            .ok();
        })
        .detach();
    }

    fn set_sandbox_state(&mut self, id: &str, state: &str, cx: &mut Context<Self>) {
        if let Some(sandbox) = self.sandboxes.iter_mut().find(|s| s.id == id) {
            sandbox.state = state.to_string();
        }
        self.busy.insert(id.to_string());
        self.changed(cx);
    }

    pub fn start_sandbox(&mut self, id: String, cx: &mut Context<Self>) {
        self.set_sandbox_state(&id, "starting", cx);
        let path = format!("{}/start", api::sandbox_path(&id));
        self.power(cx, &id, "start", move |c| c.post::<Sandbox>(&path, json!({})), |this, sandbox, cx| {
            this.upsert_sandbox(sandbox, cx);
        });
    }

    pub fn stop_sandbox(&mut self, id: String, cx: &mut Context<Self>) {
        self.set_sandbox_state(&id, "stopping", cx);
        let path = format!("{}/stop", api::sandbox_path(&id));
        self.power(cx, &id, "stop", move |c| c.post::<Sandbox>(&path, json!({})), |this, sandbox, cx| {
            this.upsert_sandbox(sandbox, cx);
        });
    }

    pub fn rename_sandbox(&mut self, id: String, name: String, cx: &mut Context<Self>) {
        let path = api::sandbox_path(&id);
        self.act(cx, "Could not rename the sandbox", move |c| c.patch::<Sandbox>(&path, json!({ "name": name })), |this, sandbox, cx| {
            for session in this.sessions.iter_mut().filter(|s| s.sandbox_id == sandbox.id) {
                session.sandbox_name = sandbox.name.clone();
            }
            this.toast(format!("Renamed to {}", sandbox.name), None, false, cx);
            this.upsert_sandbox(sandbox, cx);
        });
    }

    pub fn create_sandbox_with(
        &mut self,
        body: serde_json::Value,
        cx: &mut Context<Self>,
        done: impl FnOnce(&mut Self, Sandbox, &mut Context<Self>) + 'static,
        failed: impl FnOnce(&mut Self, ApiError, &mut Context<Self>) + 'static,
    ) {
        let task = self.call(cx, move |c| c.post::<Sandbox>("/api/v1/sandboxes", body));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| match result {
                Ok(sandbox) => {
                    this.upsert_sandbox(sandbox.clone(), cx);
                    done(this, sandbox, cx);
                }
                Err(error) if error.unauthorized() => this.fail("Could not create the sandbox", error, cx),
                Err(error) => failed(this, error, cx),
            })
            .ok();
        })
        .detach();
    }

    pub fn upsert_sandbox(&mut self, sandbox: Sandbox, cx: &mut Context<Self>) {
        match self.sandboxes.iter_mut().find(|s| s.id == sandbox.id) {
            Some(existing) => *existing = sandbox,
            None => {
                self.sandboxes.push(sandbox);
                self.sandboxes.sort_by(|a, b| a.name.cmp(&b.name));
            }
        }
        self.changed(cx);
    }

    pub fn start_session(&mut self, request: SessionRequest, cx: &mut Context<Self>) {
        let prompt = request.prompt.clone();
        cx.spawn(async move |this, cx| {
            let result = Self::launch_session(this.clone(), request, cx).await;
            this.update(cx, |this, cx| match result {
                Ok(session) => {
                    if !this.sessions.iter().any(|s| s.id == session.id) {
                        this.sessions.insert(0, session.clone());
                    }
                    this.refresh_sessions(&session.sandbox_id.clone(), cx);
                    this.dismiss_toast(cx);
                    this.changed(cx);
                    cx.emit(StoreEvent::SessionStarted(session));
                }
                Err(error) => {
                    this.fail("Could not start the session", error, cx);
                    cx.emit(StoreEvent::SessionFailed(prompt));
                }
            })
            .ok();
        })
        .detach();
    }

    async fn launch_session(this: gpui::WeakEntity<Self>, request: SessionRequest, cx: &mut gpui::AsyncApp) -> ApiResult<Session> {
        let gone = || ApiError { status: 0, message: "The app closed the request".into(), link: None, fits: None };
        let progress = |this: &gpui::WeakEntity<Self>, cx: &mut gpui::AsyncApp, text: String| {
            this.update(cx, |this, cx| this.toast(text, None, false, cx)).ok();
        };
        let (sandbox_id, fresh) = match request.target {
            SessionTarget::Running(id) => (id, false),
            SessionTarget::Starting(id) => (id, true),
            SessionTarget::Stopped(id) => {
                let name = this.update(cx, |this, cx| {
                    this.set_sandbox_state(&id, "starting", cx);
                    this.sandbox(&id).map(|s| s.name.clone()).unwrap_or_else(|| "the sandbox".into())
                }).map_err(|_| gone())?;
                progress(&this, cx, format!("Starting {name}…"));
                let path = format!("{}/start", api::sandbox_path(&id));
                let started = this.update(cx, |this, cx| this.call(cx, move |c| c.post::<Sandbox>(&path, json!({})))).map_err(|_| gone())?.await;
                if let Err(error) = started {
                    this.update(cx, |this, cx| this.refresh_sandbox(&id, cx)).ok();
                    return Err(error);
                }
                (id, true)
            }
            SessionTarget::New => {
                progress(&this, cx, format!("Creating a {FIRST_SANDBOX_SIZE} sandbox…"));
                let created = this
                    .update(cx, |this, cx| this.call(cx, |c| c.post::<Sandbox>("/api/v1/sandboxes", json!({ "size": FIRST_SANDBOX_SIZE }))))
                    .map_err(|_| gone())?
                    .await?;
                let id = created.id.clone();
                this.update(cx, |this, cx| this.upsert_sandbox(created, cx)).ok();
                (id, true)
            }
        };
        if fresh {
            let deadline = std::time::Instant::now() + Duration::from_secs(240);
            loop {
                let path = api::sandbox_path(&sandbox_id);
                let current = this.update(cx, |this, cx| this.call(cx, move |c| c.get::<Sandbox>(&path))).map_err(|_| gone())?.await;
                match current {
                    Ok(sandbox) if sandbox.running() && !sandbox.worker_offline => {
                        this.update(cx, |this, cx| this.upsert_sandbox(sandbox, cx)).ok();
                        break;
                    }
                    Ok(sandbox) if sandbox.state == "error" => {
                        let reason = if sandbox.error.is_empty() { String::new() } else { format!(": {}", sandbox.error) };
                        return Err(ApiError { status: 500, message: format!("{} did not start{reason}", sandbox.name), link: None, fits: None });
                    }
                    Ok(sandbox) if matches!(sandbox.state.as_str(), "stopped" | "stopping" | "deleting") => {
                        return Err(ApiError { status: 409, message: format!("{} is {}", sandbox.name, sandbox.state), link: None, fits: None });
                    }
                    Ok(sandbox) => progress(&this, cx, format!("Starting {}…", sandbox.name)),
                    Err(error) if error.status != 0 && error.status < 500 => return Err(error),
                    Err(_) => {}
                }
                if std::time::Instant::now() > deadline {
                    return Err(ApiError { status: 504, message: "The sandbox is taking long to start. Try again in a minute.".into(), link: None, fits: None });
                }
                cx.background_executor().timer(Duration::from_secs(2)).await;
            }
        }
        let mut prompt = request.prompt.trim().to_string();
        let mut uploaded = Vec::new();
        for file in &request.files {
            let name = file.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_else(|| "file".into());
            progress(&this, cx, format!("Uploading {name}…"));
            let bytes = std::fs::read(file).map_err(|e| ApiError { status: 0, message: format!("Could not read {name}: {e}"), link: None, fits: None })?;
            let path = format!("{}/uploads?name={}", api::sandbox_path(&sandbox_id), api::escape(&name));
            let saved = this.update(cx, |this, cx| this.call(cx, move |c| c.upload::<api::Upload>(&path, bytes))).map_err(|_| gone())?.await;
            match saved {
                Ok(saved) => uploaded.push(saved.path),
                Err(error) => return Err(ApiError { message: format!("Could not upload {name}: {}", error.message), ..error }),
            }
        }
        if !uploaded.is_empty() {
            prompt = [prompt, uploaded.join("\n")].into_iter().filter(|p| !p.is_empty()).collect::<Vec<_>>().join("\n\n");
        }
        progress(&this, cx, "Starting Claude…".into());
        let deadline = std::time::Instant::now() + Duration::from_secs(90);
        let mut body = serde_json::Map::new();
        body.insert("prompt".into(), json!(prompt));
        if !request.cwd.trim().is_empty() {
            body.insert("cwd".into(), json!(request.cwd.trim()));
        }
        if !request.model.is_empty() {
            body.insert("model".into(), json!(request.model));
        }
        let body = serde_json::Value::Object(body);
        loop {
            let path = format!("{}/sessions", api::sandbox_path(&sandbox_id));
            let payload = body.clone();
            let result = this.update(cx, |this, cx| this.call(cx, move |c| c.post::<Session>(&path, payload))).map_err(|_| gone())?.await;
            match result {
                Err(error) if fresh && (error.status == 0 || error.status == 409 || error.status >= 502) && std::time::Instant::now() < deadline => {
                    cx.background_executor().timer(Duration::from_secs(3)).await;
                }
                other => return other,
            }
        }
    }

    fn refresh_sandbox(&mut self, id: &str, cx: &mut Context<Self>) {
        let path = api::sandbox_path(id);
        let task = self.call(cx, move |c| c.get::<Sandbox>(&path));
        cx.spawn(async move |this, cx| {
            if let Ok(sandbox) = task.await {
                this.update(cx, |this, cx| this.upsert_sandbox(sandbox, cx)).ok();
            }
        })
        .detach();
    }

    pub fn archive_session(&mut self, sandbox_id: String, session_id: String, archive: bool, cx: &mut Context<Self>) {
        self.archive_session_then(sandbox_id, session_id, archive, |_, _| {}, cx);
    }

    pub fn archive_session_then(&mut self, sandbox_id: String, session_id: String, archive: bool, then: impl FnOnce(&mut Self, &mut Context<Self>) + 'static, cx: &mut Context<Self>) {
        let path = format!("{}/{}", api::session_path(&sandbox_id, &session_id), if archive { "archive" } else { "restore" });
        if let Some(session) = self.sessions.iter_mut().find(|s| s.sandbox_id == sandbox_id && s.id == session_id) {
            session.archived = archive;
        }
        self.changed(cx);
        let what = if archive { "Could not archive the session" } else { "Could not restore the session" };
        if archive && let Some(session) = self.sessions.iter_mut().find(|s| s.sandbox_id == sandbox_id && s.id == session_id) {
            session.running = false;
            session.working = false;
            session.waiting = false;
        }
        self.act(cx, what, move |c| c.post_unit(&path, json!({})), move |this, _, cx| {
            this.toast(if archive { "Session archived" } else { "Session restored" }, None, false, cx);
            this.refresh_sessions(&sandbox_id, cx);
            then(this, cx);
        });
    }

    pub fn switch_model(&mut self, sandbox_id: String, session_id: String, model: String, cx: &mut Context<Self>) {
        let path = format!("{}/sessions/{}/model", api::sandbox_path(&sandbox_id), api::escape(&session_id));
        let label = crate::models::label(&model);
        self.act(cx, "Could not switch the model", move |c| c.post_unit(&path, json!({ "model": model })), move |this, _, cx| {
            this.toast(format!("Switching to {label}"), Some("Claude may ask you to confirm. It uses the new model from the next message on.".into()), false, cx);
            this.refresh_sessions(&sandbox_id, cx);
        });
    }

    pub fn open_port(&mut self, sandbox_id: String, port: u16, cx: &mut Context<Self>) {
        let path = format!("{}/ports/{}/url", api::sandbox_path(&sandbox_id), port);
        self.act(cx, "Could not open the preview", move |c| c.post::<AccessUrl>(&path, json!({})), |this, access, cx| {
            cx.open_url(&access.url);
            this.toast("Opened the preview in your browser", None, false, cx);
        });
    }

    pub fn load_listening(&mut self, sandbox_id: String, cx: &mut Context<Self>) {
        let path = format!("{}/listening", api::sandbox_path(&sandbox_id));
        let task = self.call(cx, move |c| c.get::<Vec<ListeningPort>>(&path));
        cx.spawn(async move |this, cx| {
            if let Ok(ports) = task.await {
                this.update(cx, |this, cx| {
                    this.listening.insert(sandbox_id, ports);
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    pub fn run_routine(&mut self, id: String, cx: &mut Context<Self>) {
        let path = format!("/api/v1/routines/{}/run", api::escape(&id));
        self.busy.insert(id.clone());
        cx.notify();
        self.act(cx, "Could not run the routine", move |c| c.post::<serde_json::Value>(&path, json!({})), move |this, value, cx| {
            this.busy.remove(&id);
            let mut skipped = None;
            if let Ok(run) = serde_json::from_value::<Run>(value.get("run").cloned().unwrap_or(value.clone())) {
                if run.status == "skipped" {
                    skipped = Some(if run.reason.is_empty() { "a run is still going".to_string() } else { run.reason.clone() });
                }
                if !run.id.is_empty() {
                    this.apply_run_answer(run);
                }
            }
            match skipped {
                Some(reason) => this.toast(format!("Skipped: {reason}"), None, false, cx),
                None => this.toast("Routine started", None, false, cx),
            }
            this.changed(cx);
        });
    }

    pub fn answer_login(&mut self, request: LoginRequest, action: &'static str, cx: &mut Context<Self>) {
        let path = format!("{}/login-requests/{}/answer", api::sandbox_path(&request.sandbox_id), api::escape(&request.id));
        self.act(cx, "Could not answer the sign-in request", move |c| c.post::<LoginRequest>(&path, json!({ "action": action })), |this, updated, cx| {
            this.logins.retain(|l| l.id != updated.id);
            if updated.open() {
                this.logins.push(updated);
            }
            this.changed(cx);
        });
    }


    pub fn dashboard_url(&self, path: &str) -> String {
        format!("{}{}", self.server, path)
    }

    pub fn open_dashboard(&mut self, path: &str, cx: &mut Context<Self>) {
        let fallback = self.dashboard_url(path);
        let next = path.to_string();
        let task = self.call(cx, move |c| c.post::<api::LoginLink>("/api/v1/auth/login-link", json!({ "next": next })));
        cx.spawn(async move |_, cx| {
            let url = match task.await {
                Ok(link) if !link.url.is_empty() => link.url,
                _ => fallback,
            };
            cx.update(|cx| cx.open_url(&url));
        })
        .detach();
    }
}

pub fn desktop_path(sandbox_name: &str) -> String {
    format!("/sandboxes/{}?tab=desktop", api::escape(sandbox_name))
}

fn panic_error() -> ApiError {
    ApiError { status: 0, message: "request failed".into(), link: None, fits: None }
}

pub fn sessions_of<'a>(sessions: &'a [Session], sandbox_id: &str) -> Vec<&'a Session> {
    let mut list: Vec<&Session> = sessions.iter().filter(|s| s.sandbox_id == sandbox_id && !s.archived).collect();
    list.sort_by_cached_key(|s| std::cmp::Reverse(parse_rfc3339(&s.updated_at).unwrap_or_default()));
    list
}

pub fn preview_link_at(link: &str, target: &str) -> String {
    if !target.starts_with('/') || target.starts_with("//") || target.split(['?', '#']).next().unwrap_or("").split('/').any(|s| s == "." || s == "..") {
        return link.to_string();
    }
    let Some(scheme_end) = link.find("://") else { return link.to_string() };
    let host_end = link[scheme_end + 3..].find(['/', '?', '#']).map(|i| scheme_end + 3 + i).unwrap_or(link.len());
    let origin = &link[..host_end];
    let token = link[host_end..]
        .split_once('?')
        .map(|(_, q)| q.split('#').next().unwrap_or(""))
        .unwrap_or("")
        .split('&')
        .find_map(|pair| pair.strip_prefix("_ent="))
        .unwrap_or("");
    let (before_hash, hash) = match target.split_once('#') {
        Some((p, h)) => (p, Some(h)),
        None => (target, None),
    };
    let (path, query) = before_hash.split_once('?').unwrap_or((before_hash, ""));
    let mut pairs: Vec<String> = query.split('&').filter(|p| !p.is_empty() && !p.starts_with("_ent=")).map(String::from).collect();
    pairs.push(format!("_ent={token}"));
    let mut out = format!("{origin}{path}?{}", pairs.join("&"));
    if let Some(hash) = hash {
        out.push('#');
        out.push_str(hash);
    }
    out
}

#[cfg(test)]
mod tests {
    #[test]
    fn an_action_that_works_on_a_retry_drops_its_own_error_toast_only() {
        let toast = |title: &str, error: bool| super::Toast { id: 1, title: title.to_string().into(), detail: None, error, link: None };
        let titles = vec!["Could not pause Nightly".to_string(), "Could not resume Nightly".to_string()];
        assert!(toast("Could not pause Nightly", true).failure_of(&titles));
        assert!(!toast("Could not stop box", true).failure_of(&titles));
        assert!(!toast("Could not pause Nightly", false).failure_of(&titles));
    }

    use super::*;

    fn running(id: &str, started_at: &str) -> Sandbox {
        Sandbox { id: id.into(), name: id.into(), state: "running".into(), started_at: Some(started_at.into()), ..Default::default() }
    }

    #[test]
    fn keeps_the_usage_of_a_shared_sandbox_from_its_current_boot() {
        let mut store = Store::new(Snapshot::default());
        let shared = running("sb-shared", "2026-12-21T01:00:00Z");
        store.shared_sandboxes.push(shared.clone());
        store.record_stats(shared.id.clone(), crate::api::Stats::default());
        assert!(store.stats_from_this_boot(&shared));
        let restarted = running("sb-shared", "2026-12-21T02:00:00Z");
        assert!(!store.stats_from_this_boot(&restarted));
    }

    #[test]
    fn remembers_the_default_session_model_until_settings_load() {
        let store = Store::new(Snapshot { session_model: Some("claude-opus-5-5".into()), ..Default::default() });
        assert_eq!(store.session_model().as_deref(), Some("claude-opus-5-5"));
        assert_eq!(Store::new(Snapshot::default()).session_model(), None);
    }
}

fn run_still_starting(run: &Run) -> bool {
    matches!(run.status.as_str(), "queued" | "starting" | "delivering")
}

fn run_failed_to_start(run: &Run) -> bool {
    run.status == "failed" && run.retry_at.is_none()
}
