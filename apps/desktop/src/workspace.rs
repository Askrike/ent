use std::collections::HashSet;

use gpui::{
    AnyElement, App, AppContext as _, Context, Entity, FocusHandle, Focusable, FontWeight,
    MouseButton, SharedString, Subscription, Window, actions, div, prelude::*,
    px,
};

use crate::api::{self, Client};
use crate::dialogs::{Dialog, DialogEvent};
use crate::palette::{Command, Palette, PaletteEvent, PaletteItem};
use crate::settings::{Settings, ThemeChoice, TokenOrigin};
use crate::signin::{SignIn, SignInEvent};
use crate::new_sandbox::{NewSandboxDialog, NewSandboxEvent};
use crate::store::{Link, SessionRequest, Store, StoreEvent, UpdateState};
use crate::theme::{ActiveTheme, Theme};
use crate::transcript::SessionView;
use crate::ui::{self, Icon};

actions!(
    workspace,
    [
        OpenPalette,
        NewSession,
        NewSandbox,
        GoHome,
        GoRoutines,
        ToggleTheme,
        ToggleSidebar,
        Refresh,
        NextSession,
        PreviousSession,
        NextAttention,
        OpenTerminal,
        OpenPreview,
        GoSettings,
        Dismiss,
        Quit,
        SignOut,
        Recent1,
        Recent2,
        Recent3,
        Recent4,
        Recent5,
        Recent6,
        Recent7,
        Recent8,
        Recent9,
    ]
);

actions!(
    switcher,
    [
        SwitchNext,
        SwitchPrevious,
        SwitchSearch,
        SwitchOpen,
        SwitchCancel,
        SwitchTo1,
        SwitchTo2,
        SwitchTo3,
        SwitchTo4,
        SwitchTo5,
        SwitchTo6,
        SwitchTo7,
        SwitchTo8,
        SwitchTo9,
    ]
);

pub fn bind_keys(cx: &mut App) {
    let ctx = Some("Workspace");
    cx.bind_keys([
        crate::ui::bind("secondary-k", OpenPalette, ctx),
        crate::ui::bind("secondary-shift-p", OpenPalette, ctx),
        crate::ui::bind("secondary-n", NewSession, ctx),
        crate::ui::bind("alt-c", NewSession, ctx),
        crate::ui::bind("alt-1", Recent1, ctx),
        crate::ui::bind("alt-2", Recent2, ctx),
        crate::ui::bind("alt-3", Recent3, ctx),
        crate::ui::bind("alt-4", Recent4, ctx),
        crate::ui::bind("alt-5", Recent5, ctx),
        crate::ui::bind("alt-6", Recent6, ctx),
        crate::ui::bind("alt-7", Recent7, ctx),
        crate::ui::bind("alt-8", Recent8, ctx),
        crate::ui::bind("alt-9", Recent9, ctx),
        crate::ui::bind("secondary-shift-n", NewSandbox, ctx),
        crate::ui::bind("secondary-shift-h", GoHome, ctx),
        crate::ui::bind("secondary-shift-r", GoRoutines, ctx),
        crate::ui::bind("secondary-shift-t", ToggleTheme, ctx),
        crate::ui::bind("secondary-b", ToggleSidebar, ctx),
        crate::ui::bind("secondary-r", Refresh, ctx),
        crate::ui::bind("alt-down", NextSession, ctx),
        crate::ui::bind("alt-up", PreviousSession, ctx),
        crate::ui::bind("secondary-j", NextAttention, ctx),
        crate::ui::bind("secondary-t", OpenTerminal, ctx),
        crate::ui::bind("secondary-shift-o", OpenPreview, ctx),
        crate::ui::bind("secondary-,", GoSettings, ctx),
        crate::ui::bind("escape", Dismiss, ctx),
        crate::ui::bind("secondary-q", Quit, None),
        crate::ui::bind("alt-j", SwitchNext, ctx),
        crate::ui::bind("alt-k", SwitchPrevious, ctx),
        crate::ui::bind("alt-shift-j", SwitchPrevious, ctx),
        crate::ui::bind("alt-shift-k", SwitchNext, ctx),
        crate::ui::bind("alt-/", SwitchSearch, ctx),
    ]);
    let switcher = Some("QuickSwitch");
    cx.bind_keys([
        crate::ui::bind("alt-j", SwitchNext, switcher),
        crate::ui::bind("alt-k", SwitchPrevious, switcher),
        crate::ui::bind("alt-shift-j", SwitchPrevious, switcher),
        crate::ui::bind("alt-shift-k", SwitchNext, switcher),
        crate::ui::bind("alt-down", SwitchNext, switcher),
        crate::ui::bind("alt-up", SwitchPrevious, switcher),
        crate::ui::bind("alt-/", SwitchSearch, switcher),
        crate::ui::bind("alt-enter", SwitchOpen, switcher),
        crate::ui::bind("enter", SwitchOpen, switcher),
        crate::ui::bind("escape", SwitchCancel, switcher),
        crate::ui::bind("alt-escape", SwitchCancel, switcher),
        crate::ui::bind("alt-1", SwitchTo1, switcher),
        crate::ui::bind("alt-2", SwitchTo2, switcher),
        crate::ui::bind("alt-3", SwitchTo3, switcher),
        crate::ui::bind("alt-4", SwitchTo4, switcher),
        crate::ui::bind("alt-5", SwitchTo5, switcher),
        crate::ui::bind("alt-6", SwitchTo6, switcher),
        crate::ui::bind("alt-7", SwitchTo7, switcher),
        crate::ui::bind("alt-8", SwitchTo8, switcher),
        crate::ui::bind("alt-9", SwitchTo9, switcher),
    ]);
}

struct QuickSwitch {
    sessions: Vec<(String, String)>,
    index: usize,
    focus: FocusHandle,
    scroll: gpui::ScrollHandle,
}

#[derive(Clone, PartialEq)]
pub enum Route {
    Home,
    NewSession,
    Sandbox(String),
    Session(String, String),
    Routines,
    Sandboxes,
    Templates,
    Settings,
    ExtPage(String, String),
    Desktop(String),
    Routine(String),
}

enum Modal {
    Palette(Entity<Palette>),
    Dialog(Entity<Dialog>),
    NewSandbox(Entity<NewSandboxDialog>),
    View(gpui::AnyView),
}

#[derive(Clone, PartialEq)]
enum Row {
    Label(&'static str),
    Inbox(crate::inbox::Key, bool),
    Toggle(crate::inbox::Key, Vec<crate::inbox::Mark>, bool, String),
    Recent(crate::inbox::Key),
    Login(String),
    More(usize),
    Empty(&'static str),
}

type Confirmation = Box<dyn FnOnce(&mut Workspace, &mut Window, &mut Context<Workspace>)>;

const ROW_HEIGHT: f32 = 30.;
const SESSION_ROW_HEIGHT: f32 = 42.;
pub const TOOLBAR_HEIGHT: f32 = 52.;
const SIDEBAR_WIDTH: f32 = 260.;
const RECENT_SHOWN: usize = 8;
const DOCS_URL: &str = "https://github.com/Askrike/ent";
const SWITCHER_LIMIT: usize = 30;
const KEEP_SESSION_VIEWS: usize = 6;

pub struct Workspace {
    pub store: Entity<Store>,
    settings: Settings,
    pub route: Route,
    views: Vec<Entity<SessionView>>,
    signin: Option<Entity<SignIn>>,
    modal: Option<Modal>,
    quick_switch: Option<QuickSwitch>,
    rows: Vec<Row>,
    sidebar_scroll: gpui::ScrollHandle,
    focus_handle: FocusHandle,
    authenticating: bool,
    origin: TokenOrigin,
    pub sessions_page: crate::sessions_page::SessionsPage,
    pub pending_confirm: Option<Confirmation>,
    known_logins: Option<HashSet<String>>,
    known_payments: Option<HashSet<String>>,
    pub sandbox_sessions_all: HashSet<String>,
    /// The prompt of a session the New session page is starting, shown until it opens.
    pub starting: Option<String>,
    pub new_session: Option<Entity<crate::new_session::NewSession>>,
    pub desktop: Option<Entity<crate::desktop_view::DesktopView>>,
    pub ext_page: Option<crate::ext_page::ExtPage>,
    pub settings_page: Option<Entity<crate::settings_page::SettingsPage>>,
    stats_task: Option<gpui::Task<()>>,
    marks: Option<(u64, std::collections::HashMap<(String, String), crate::notify::SessionMark>)>,
    pub sandbox_ui: crate::sandbox_page::SandboxUi,
    pub routine_ui: crate::routines_page::RoutineUi,
    _subscriptions: Vec<Subscription>,
}

impl Workspace {
    pub fn new(store: Entity<Store>, settings: Settings, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let mut subscriptions = vec![
            cx.observe_in(&store, window, |this, _, window, cx| {
                this.mark_watched_session_seen(window, cx);
                this.notify_changes(window, cx);
                this.remember_login(cx);
                cx.notify();
            }),
            cx.subscribe_in(&store, window, Self::on_store_event),
            cx.observe_window_activation(window, |this, window, cx| {
                crate::input::enter_released();
                if !window.is_window_active() {
                    this.finish_quick_switch(false, window, cx);
                }
                this.mark_watched_session_seen(window, cx);
                this.reload_ext_page_on_focus(window, cx)
            }),
            cx.observe_window_appearance(window, |this, window, cx| {
                if this.settings.theme == ThemeChoice::System {
                    cx.set_global(Theme::resolve(ThemeChoice::System, window.appearance()));
                    cx.notify();
                }
            }),
        ];
        subscriptions.shrink_to_fit();
        let remembered = remembered_from(&settings);
        let composer = cx.new(|cx| crate::new_session::NewSession::new(store.clone(), remembered, None, true, window, cx));
        subscriptions.push(cx.subscribe_in(&composer, window, |this: &mut Self, _, event: &crate::new_session::NewSessionEvent, window, cx| match event {
            crate::new_session::NewSessionEvent::Start(request) => this.start_request(request.clone(), cx),
            crate::new_session::NewSessionEvent::GoSandboxes => this.navigate(Route::Sandboxes, window, cx),
            crate::new_session::NewSessionEvent::Cancel => this.focus_handle.focus(window, cx),
        }));
        let search = cx.new(|cx| crate::input::TextInput::new(cx, "Search sessions"));
        subscriptions.push(cx.subscribe_in(&search, window, |this: &mut Self, search, event: &crate::input::InputEvent, window, cx| match event {
            crate::input::InputEvent::Changed => cx.notify(),
            crate::input::InputEvent::Cancel => {
                search.update(cx, |s, cx| s.set_text("", cx));
                this.focus_handle.focus(window, cx);
            }
            _ => {}
        }));
        let mut workspace = Self {
            sessions_page: crate::sessions_page::SessionsPage::new(composer, search),
            pending_confirm: None,
            known_logins: None,
            known_payments: None,
            starting: None,
            new_session: None,
            desktop: None,
            ext_page: None,
            settings_page: None,
            stats_task: None,
            sandbox_sessions_all: HashSet::new(),
            marks: None,
            sandbox_ui: Default::default(),
            routine_ui: Default::default(),
            store,
            route: Route::Home,
            views: Vec::new(),
            signin: None,
            modal: None,
            quick_switch: None,
            rows: Vec::new(),
            sidebar_scroll: gpui::ScrollHandle::new(),
            focus_handle: cx.focus_handle(),
            authenticating: false,
            origin: settings.token_origin,
            settings,
            _subscriptions: subscriptions,
        };
        workspace.restore_sign_in(window, cx);
        workspace
    }

    fn restore_sign_in(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let server = self.settings.server.clone();
        if !self.settings.signed_in || server.is_empty() {
            self.show_sign_in(None, window, cx);
            return;
        }
        self.authenticating = true;
        if let Some((sandbox_id, session_id)) = self.settings.last_session.clone() {
            if self.store.read(cx).session(&sandbox_id, &session_id).is_some() {
                self.route = Route::Session(sandbox_id.clone(), session_id.clone());
            }
        }
        let read = cx.read_credentials(&server);
        cx.spawn_in(window, async move |this, cx| {
            let found = read.await;
            this.update_in(cx, |this, window, cx| {
                this.authenticating = false;
                match found {
                    Ok(Some((_, token))) if !token.is_empty() => {
                        let client = Client::new(&server, &String::from_utf8_lossy(&token));
                        this.connect(client, window, cx);
                    }
                    Ok(_) => this.show_sign_in(Some("Sign in again to continue.".into()), window, cx),
                    Err(error) => this.show_sign_in(Some(format!("Could not read the system keychain: {error}")), window, cx),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn show_sign_in(&mut self, notice: Option<String>, window: &mut Window, cx: &mut Context<Self>) {
        let server = self.settings.server.clone();
        let back = self.settings.servers.iter().find(|s| s.url != server).map(|s| api::host_of(&s.url));
        self.open_sign_in(server, notice, back, false, window, cx);
        self.views.clear();
    }

    fn open_sign_in(&mut self, server: String, notice: Option<String>, back: Option<String>, adding: bool, window: &mut Window, cx: &mut Context<Self>) {
        let signin = cx.new(|cx| SignIn::new(server, notice, back, adding, window, cx));
        self._subscriptions.push(cx.subscribe_in(&signin, window, |this, _, event: &SignInEvent, window, cx| match event {
            SignInEvent::SignedIn { client, origin } => this.signed_in(client.clone(), *origin, window, cx),
            SignInEvent::Back => this.sign_in_back(window, cx),
        }));
        self.signin = Some(signin);
        self.modal = None;
        cx.notify();
    }

    fn add_server(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let connected = self.store.read(cx).client.is_some();
        let back = connected.then(|| api::host_of(&self.settings.server));
        self.open_sign_in(String::new(), None, back, true, window, cx);
    }

    fn sign_in_back(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.store.read(cx).client.is_some() {
            self.signin = None;
            self.focus_handle.focus(window, cx);
            cx.notify();
            return;
        }
        let current = self.settings.server.clone();
        if let Some(other) = self.settings.servers.iter().find(|s| s.url != current).map(|s| s.url.clone()) {
            self.switch_server(other, window, cx);
        }
    }

    fn leave_server(&mut self, cx: &mut Context<Self>) {
        self.store.update(cx, |store, cx| store.disconnect(cx));
        self.views.clear();
        self.desktop = None;
        self.ext_page = None;
        self.starting = None;
        self.new_session = None;
        self.settings_page = None;
        self.modal = None;
        self.pending_confirm = None;
        self.marks = None;
        self.known_logins = None;
        self.known_payments = None;
    }

    pub fn switch_server(&mut self, url: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(saved) = self.settings.saved(&url).cloned() else { return };
        if url == self.settings.server && self.signin.is_none() && self.store.read(cx).client.is_some() {
            return;
        }
        self.leave_server(cx);
        self.settings.server = url;
        self.settings.signed_in = true;
        self.settings.token_origin = saved.token_origin;
        self.origin = saved.token_origin;
        self.settings.last_session = saved.last_session;
        self.settings.save();
        self.route = Route::Home;
        self.signin = None;
        self.restore_sign_in(window, cx);
        cx.notify();
    }

    fn remember_login(&mut self, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        let Some(login) = store.me.as_ref().map(|me| me.login.clone()).filter(|l| !l.is_empty()) else { return };
        if store.server == self.settings.server && self.settings.set_login(&store.server, &login) {
            self.settings.save();
        }
    }

    fn signed_in(&mut self, client: Client, origin: TokenOrigin, window: &mut Window, cx: &mut Context<Self>) {
        let server = client.base.to_string();
        if server != self.settings.server || self.store.read(cx).client.is_some() {
            self.leave_server(cx);
            self.settings.last_session = self.settings.saved(&server).and_then(|s| s.last_session.clone());
        }
        let save = cx.write_credentials(&server, "ent", client.token().as_bytes());
        cx.spawn(async move |this, cx| {
            if save.await.is_err() {
                this.update(cx, |this, cx| {
                    this.settings.signed_in = false;
                    this.settings.save();
                    this.store.update(cx, |store, cx| {
                        store.toast(
                            "Signed in",
                            Some("Your computer has no unlocked password store (keychain) for ent to keep your sign-in in, so you will sign in again the next time you open the app.".to_string()),
                            false,
                            cx,
                        )
                    });
                })
                .ok();
            }
        })
        .detach();
        self.settings.remember_server(&server, origin);
        self.settings.server = server;
        self.settings.signed_in = true;
        self.settings.token_origin = origin;
        self.origin = origin;
        self.settings.save();
        self.signin = None;
        self.route = Route::Home;
        self.connect(client, window, cx);
    }

    fn connect(&mut self, client: Client, window: &mut Window, cx: &mut Context<Self>) {
        self.signin = None;
        self.store.update(cx, |store, cx| store.connect(client, cx));
        if self.settings.last_build != crate::updater::BUILD {
            if !self.settings.last_build.is_empty() {
                let label = crate::updater::version_label();
                self.store.update(cx, |store, cx| store.toast("ent was updated", Some(format!("You are now on {label}.")), false, cx));
            }
            self.settings.last_build = crate::updater::BUILD.to_string();
            self.settings.save();
        }
        if let Route::Session(sandbox_id, session_id) = self.route.clone() {
            self.open_session(sandbox_id, session_id, window, cx);
        } else if self.route == Route::Home {
            self.sessions_page.composer.focus_handle(cx).focus(window, cx);
        } else {
            self.focus_handle.focus(window, cx);
        }
        cx.notify();
    }

    fn on_store_event(&mut self, _: &Entity<Store>, event: &StoreEvent, window: &mut Window, cx: &mut Context<Self>) {
        match event {
            StoreEvent::Unauthorized => {
                if self.signin.is_none() {
                    self.store.update(cx, |store, cx| store.disconnect(cx));
                    self.settings.signed_in = false;
                    self.settings.save();
                    self.show_sign_in(Some("You were signed out. Continue in browser to sign in again; if the server paused your account, the page there says why.".into()), window, cx);
                }
            }
            StoreEvent::SessionStarted(session) => {
                self.starting = None;
                self.open_session(session.sandbox_id.clone(), session.id.clone(), window, cx);
            }
            StoreEvent::SessionFailed(prompt) => {
                self.starting = None;
                let prompt = prompt.clone();
                let composer = self.new_session.clone().filter(|_| self.route == Route::NewSession).unwrap_or_else(|| self.sessions_page.composer.clone());
                composer.update(cx, |c, cx| c.restore_prompt(prompt, cx));
            }
            StoreEvent::ShowDesktop(sandbox_id) => self.navigate(Route::Desktop(sandbox_id.clone()), window, cx),
            StoreEvent::OpenSandbox(sandbox_id) => self.navigate(Route::Sandbox(sandbox_id.clone()), window, cx),
            StoreEvent::OpenSession(sandbox_id, session_id) => self.open_session(sandbox_id.clone(), session_id.clone(), window, cx),
            StoreEvent::OpenRoutine(id) => self.navigate(Route::Routine(id.clone()), window, cx),
            StoreEvent::SettingsChanged => {}
        }
    }

    pub fn open_session(&mut self, sandbox_id: String, session_id: String, window: &mut Window, cx: &mut Context<Self>) {
        let position = self.views.iter().position(|v| {
            let v = v.read(cx);
            v.sandbox_id == sandbox_id && v.session_id == session_id
        });
        let view = match position {
            Some(index) => self.views.remove(index),
            None => {
                let store = self.store.clone();
                let (sb, ss) = (sandbox_id.clone(), session_id.clone());
                cx.new(|cx| SessionView::new(store, sb, ss, window, cx))
            }
        };
        self.views.insert(0, view.clone());
        self.views.truncate(KEEP_SESSION_VIEWS);
        self.route = Route::Session(sandbox_id.clone(), session_id.clone());
        self.store.update(cx, |store, cx| store.mark_opened(&sandbox_id, &session_id, cx));
        self.settings.set_last_session(Some((sandbox_id, session_id)));
        self.settings.save();
        focus_composer(&view, window, cx);
        self.reveal_selection(cx);
        cx.notify();
    }

    pub fn navigate(&mut self, route: Route, window: &mut Window, cx: &mut Context<Self>) {
        match route {
            Route::Session(sandbox_id, session_id) => self.open_session(sandbox_id, session_id, window, cx),
            other => {
                if let Route::Sandbox(id) = &other {
                    let id = id.clone();
                    self.store.update(cx, |store, cx| {
                        if store.sandbox(&id).is_some_and(|s| s.running()) {
                            store.load_listening(id.clone(), cx);
                        }
                    });
                }
                if other == Route::Routines {
                    self.store.update(cx, |store, cx| store.load_routines(cx));
                    self.load_routine_health(cx);
                }
                if let Route::Routine(id) = &other {
                    self.open_routine_page(id.clone(), cx);
                }
                if other == Route::Templates {
                    self.store.update(cx, |store, cx| store.load_templates(cx));
                }
                if other == Route::Settings {
                    self.store.update(cx, |store, cx| store.load_settings(cx));
                    self.settings_page = None;
                }
                self.route = other;
                self.start_stats_polling(cx);
                if self.route == Route::Home {
                    self.sessions_page.composer.focus_handle(cx).focus(window, cx);
                } else {
                    self.focus_handle.focus(window, cx);
                }
                self.reveal_selection(cx);
                cx.notify();
            }
        }
    }

    pub fn navigate_home(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.navigate(Route::Home, window, cx);
    }

    fn start_stats_polling(&mut self, cx: &mut Context<Self>) {
        if !matches!(self.route, Route::Sandbox(_) | Route::Sandboxes) {
            self.stats_task = None;
            return;
        }
        self.stats_task = Some(cx.spawn(async move |this, cx| {
            loop {
                let Ok(still) = this.update(cx, |this, cx| {
                    let ids: Vec<String> = match &this.route {
                        Route::Sandbox(id) => vec![id.clone()],
                        Route::Sandboxes => this.store.read(cx).sandboxes.iter().chain(this.store.read(cx).shared_sandboxes.iter()).filter(|s| s.running()).map(|s| s.id.clone()).collect(),
                        _ => return false,
                    };
                    let running: Vec<String> = ids.into_iter().filter(|id| this.store.read(cx).any_sandbox(id).is_some_and(|s| s.running())).collect();
                    this.store.update(cx, |store, cx| store.load_stats(running, cx));
                    true
                }) else {
                    return;
                };
                if !still {
                    return;
                }
                cx.background_executor().timer(std::time::Duration::from_secs(5)).await;
            }
        }));
    }

    fn current_view(&self, cx: &App) -> Option<Entity<SessionView>> {
        let Route::Session(sandbox_id, session_id) = &self.route else { return None };
        self.views
            .iter()
            .find(|v| {
                let v = v.read(cx);
                &v.sandbox_id == sandbox_id && &v.session_id == session_id
            })
            .cloned()
    }

    fn current_sandbox_id(&self, cx: &App) -> Option<String> {
        match &self.route {
            Route::Sandbox(id) | Route::Session(id, _) | Route::Desktop(id) => Some(id.clone()),
            _ => {
                let store = self.store.read(cx);
                store.sandboxes.iter().find(|s| s.running()).map(|s| s.id.clone())
            }
        }
    }

    fn mark_watched_session_seen(&mut self, window: &Window, cx: &mut Context<Self>) {
        if !window.is_window_active() {
            return;
        }
        let Some((sandbox_id, session_id)) = self.current_key() else { return };
        if !self.store.read(cx).sessions.iter().any(|s| s.sandbox_id == sandbox_id && s.id == session_id && s.unread) {
            return;
        }
        self.store.update(cx, |store, cx| store.mark_seen(&sandbox_id, &session_id, cx));
    }

    fn current_key(&self) -> Option<crate::inbox::Key> {
        match &self.route {
            Route::Session(a, b) => Some((a.clone(), b.clone())),
            _ => None,
        }
    }

    fn rebuild_rows(&mut self, cx: &App) {
        let store = self.store.read(cx);
        let current = self.current_key();
        let inbox = crate::inbox::inbox(store, current.as_ref());
        let logins = crate::inbox::orphan_logins(store);
        let recent = crate::inbox::recent(store, current.as_ref(), RECENT_SHOWN);
        let mut rows = Vec::new();
        if !inbox.entries.is_empty() || !logins.is_empty() {
            rows.push(Row::Label("Needs you"));
            let (entries, hidden) = crate::inbox::cap_sidebar_inbox(inbox.entries, |entry| {
                crate::inbox::entry_asks(store, entry) || current.as_ref().is_some_and(|c| &entry.root == c || entry.children.contains(c))
            });
            for entry in &entries {
                rows.push(Row::Inbox(entry.root.clone(), false));
                if entry.children.is_empty() {
                    continue;
                }
                let family = format!("{}/{}", entry.root.0, entry.root.1);
                let holds_current = current.as_ref().is_some_and(|c| entry.children.contains(c));
                let open = holds_current || self.settings.open_families.contains(&family);
                let marks = entry.children.iter().filter_map(|(a, b)| store.session(a, b)).map(|s| crate::inbox::family_mark(store, s)).collect();
                rows.push(Row::Toggle(entry.root.clone(), marks, open, family));
                if open {
                    for child in &entry.children {
                        rows.push(Row::Inbox(child.clone(), true));
                    }
                }
            }
            for login in logins {
                rows.push(Row::Login(login.id.clone()));
            }
            if hidden > 0 {
                rows.push(Row::More(hidden));
            }
        }
        if !recent.is_empty() {
            rows.push(Row::Label("Recent"));
            for session in recent {
                rows.push(Row::Recent(crate::inbox::key(session)));
            }
        }
        if rows.is_empty() {
            rows.push(Row::Empty(if store.loaded || !store.sessions.is_empty() { "Nothing needs you right now." } else { "Loading…" }));
        }
        self.rows = rows;
    }

    fn row_route(row: &Row) -> Option<Route> {
        match row {
            Row::Inbox((a, b), _) | Row::Recent((a, b)) => Some(Route::Session(a.clone(), b.clone())),
            _ => None,
        }
    }

    fn reveal_selection(&mut self, cx: &App) {
        self.rebuild_rows(cx);
        let route = self.route.clone();
        if let Some(index) = self.rows.iter().position(|r| Self::row_route(r).as_ref() == Some(&route)) {
            self.sidebar_scroll.scroll_to_item(index);
        }
    }

    fn step_session(&mut self, delta: isize, window: &mut Window, cx: &mut Context<Self>) {
        self.rebuild_rows(cx);
        let mut targets: Vec<Route> = Vec::new();
        for route in self.rows.iter().filter_map(Self::row_route) {
            if !targets.contains(&route) {
                targets.push(route);
            }
        }
        if targets.is_empty() {
            return;
        }
        let current = targets.iter().position(|r| *r == self.route);
        let next = match current {
            Some(i) => (i as isize + delta).rem_euclid(targets.len() as isize) as usize,
            None if delta > 0 => 0,
            None => targets.len() - 1,
        };
        self.navigate(targets[next].clone(), window, cx);
    }

    fn jump_recent(&mut self, index: usize, window: &mut Window, cx: &mut Context<Self>) {
        let current = self.current_key();
        let target = self
            .store
            .read(cx)
            .recent_sessions()
            .into_iter()
            .map(crate::inbox::key)
            .filter(|key| Some(key) != current.as_ref())
            .nth(index);
        if let Some((sandbox_id, session_id)) = target {
            if self.modal.is_some() {
                self.close_modal(window, cx);
            }
            self.open_session(sandbox_id, session_id, window, cx);
        }
    }

    fn toggle_sidebar_family(&mut self, family: String, cx: &mut Context<Self>) {
        if let Some(at) = self.settings.open_families.iter().position(|f| *f == family) {
            self.settings.open_families.remove(at);
        } else {
            self.settings.open_families.push(family);
        }
        self.settings.save();
        cx.notify();
    }

    fn switch_step(&mut self, delta: isize, window: &mut Window, cx: &mut Context<Self>) {
        if let Some(switch) = self.quick_switch.as_mut() {
            let count = switch.sessions.len() as isize;
            switch.index = (switch.index as isize + delta).rem_euclid(count) as usize;
            switch.scroll.scroll_to_item(switch.index);
            cx.notify();
            return;
        }
        let current = match &self.route {
            Route::Session(a, b) => Some((a.clone(), b.clone())),
            _ => None,
        };
        let sessions: Vec<(String, String)> = self
            .store
            .read(cx)
            .recent_sessions()
            .into_iter()
            .map(|s| (s.sandbox_id.clone(), s.id.clone()))
            .filter(|key| Some(key) != current.as_ref())
            .take(SWITCHER_LIMIT)
            .collect();
        if sessions.is_empty() {
            self.store.update(cx, |store, cx| store.toast("No other sessions yet", None, false, cx));
            return;
        }
        if self.modal.is_some() {
            self.close_modal(window, cx);
        }
        let index = if delta > 0 { 0 } else { sessions.len() - 1 };
        let switch = QuickSwitch { sessions, index, focus: cx.focus_handle(), scroll: gpui::ScrollHandle::new() };
        switch.scroll.scroll_to_item(index);
        switch.focus.focus(window, cx);
        self.quick_switch = Some(switch);
        cx.notify();
    }

    fn switch_to(&mut self, index: usize, window: &mut Window, cx: &mut Context<Self>) {
        let Some(switch) = self.quick_switch.as_mut() else { return };
        if index >= switch.sessions.len() {
            return;
        }
        switch.index = index;
        self.finish_quick_switch(true, window, cx);
    }

    fn finish_quick_switch(&mut self, open: bool, window: &mut Window, cx: &mut Context<Self>) {
        let Some(switch) = self.quick_switch.take() else { return };
        let target = switch.sessions.get(switch.index).cloned();
        match target {
            Some((sandbox_id, session_id)) if open => self.open_session(sandbox_id, session_id, window, cx),
            _ => {
                match self.current_view(cx) {
                    Some(view) => focus_composer(&view, window, cx),
                    None => self.focus_handle.focus(window, cx),
                }
                cx.notify();
            }
        }
    }

    fn switch_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.quick_switch = None;
        self.open_palette(false, window, cx);
    }

    fn render_quick_switch(&mut self, window: &mut Window, cx: &mut Context<Self>) -> Option<AnyElement> {
        let switch = self.quick_switch.as_ref()?;
        if !window.modifiers().alt {
            cx.defer_in(window, |this, window, cx| {
                if !window.modifiers().alt {
                    this.finish_quick_switch(true, window, cx);
                }
            });
        }
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let mut rows = Vec::with_capacity(switch.sessions.len());
        for (index, (sandbox_id, session_id)) in switch.sessions.iter().enumerate() {
            let Some(session) = store.session(sandbox_id, session_id) else { continue };
            let selected = index == switch.index;
            let mark = crate::inbox::mark(store, session);
            let meta: SharedString = if session.cwd.is_empty() {
                session.sandbox_name.clone().into()
            } else {
                format!("{} · {}", session.sandbox_name, ui::short_path(&session.cwd)).into()
            };
            let title: SharedString = crate::inbox::title(session).into();
            rows.push(
                div()
                    .id(("switch", index))
                    .h(px(44.))
                    .mx_1p5()
                    .px_2p5()
                    .flex()
                    .items_center()
                    .gap_2p5()
                    .rounded(px(8.))
                    .cursor_pointer()
                    .when(selected, |d| d.bg(theme.selected))
                    .on_mouse_move(cx.listener(move |this, _, _, cx| {
                        if let Some(switch) = this.quick_switch.as_mut()
                            && switch.index != index
                        {
                            switch.index = index;
                            cx.notify();
                        }
                    }))
                    .on_click(cx.listener(move |this, _, window, cx| this.switch_to(index, window, cx)))
                    .child(crate::sessions_page::sidebar_mark(("switch-mark", index), mark, &theme))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().truncate().text_size(px(13.5)).text_color(theme.text).when(mark == crate::inbox::Mark::Unread, |d| d.font_weight(FontWeight::SEMIBOLD)).child(title))
                            .child(div().truncate().text_size(px(11.5)).text_color(theme.faint).child(meta)),
                    )
                    .when(index < 9, |d| d.child(ui::kbd(&format!("alt-{}", index + 1), cx)))
                    .into_any_element(),
            );
        }
        let hint = format!("Release {} to open · J down · K up · / search", if cfg!(target_os = "macos") { "⌥" } else { "Alt" });
        Some(
            div()
                .id("quick-switch-overlay")
                .absolute()
                .inset_0()
                .flex()
                .flex_col()
                .items_center()
                .pt(px(96.))
                .on_mouse_down(MouseButton::Left, cx.listener(|this, _, window, cx| this.finish_quick_switch(false, window, cx)))
                .child(
                    div()
                        .key_context("QuickSwitch")
                        .track_focus(&switch.focus)
                        .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
                        .w(px(520.))
                        .rounded(px(14.))
                        .border_1()
                        .border_color(theme.border_strong)
                        .bg(theme.elevated)
                        .shadow_2xl()
                        .overflow_hidden()
                        .flex()
                        .flex_col()
                        .child(div().px_4().pt_3().pb_1p5().child(ui::section_label("Recent sessions", cx)))
                        .child(
                            div()
                                .id("quick-switch-list")
                                .max_h(px(44. * 10. + 8.))
                                .overflow_y_scroll()
                                .track_scroll(&switch.scroll)
                                .pb_1p5()
                                .flex()
                                .flex_col()
                                .children(rows),
                        )
                        .child(div().h(px(1.)).bg(theme.border))
                        .child(div().px_4().py_2().text_size(px(11.5)).text_color(theme.faint).child(hint)),
                )
                .into_any_element(),
        )
    }

    fn next_attention(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        let list: Vec<(String, String)> = crate::inbox::inbox(store, None)
            .entries
            .into_iter()
            .flat_map(|entry| entry.root_shown.then_some(entry.root).into_iter().chain(entry.children))
            .collect();
        if list.is_empty() {
            self.store.update(cx, |store, cx| store.toast("Nothing needs you right now", None, false, cx));
            return;
        }
        let current = list.iter().position(|(a, b)| Route::Session(a.clone(), b.clone()) == self.route);
        let next = current.map(|i| (i + 1) % list.len()).unwrap_or(0);
        let (a, b) = list[next].clone();
        self.open_session(a, b, window, cx);
    }

    fn toggle_theme(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let dark = cx.theme().dark;
        self.settings.theme = if dark { ThemeChoice::Light } else { ThemeChoice::Dark };
        self.settings.save();
        cx.set_global(Theme::resolve(self.settings.theme, window.appearance()));
        cx.notify();
        window.refresh();
    }

    pub fn theme_choice(&self) -> ThemeChoice {
        self.settings.theme
    }

    pub fn set_theme(&mut self, choice: ThemeChoice, window: &mut Window, cx: &mut Context<Self>) {
        self.settings.theme = choice;
        self.settings.save();
        cx.set_global(Theme::resolve(choice, window.appearance()));
        window.refresh();
    }

    fn revoke(client: Client, cx: &mut Context<Self>) {
        cx.background_executor()
            .spawn(async move {
                let prefix: String = client.token().chars().take(10).collect();
                if let Ok(tokens) = client.get::<Vec<api::ApiToken>>("/api/v1/tokens") {
                    if let Some(token) = tokens.into_iter().find(|t| t.prefix == prefix) {
                        let _ = client.delete(&format!("/api/v1/tokens/{}", api::escape(&token.id)));
                    }
                }
            })
            .detach();
    }

    fn sign_out(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let server = self.settings.server.clone();
        let revoke = self.origin == TokenOrigin::Browser;
        let client = self.store.read(cx).client.clone();
        if let Some(client) = client.filter(|_| revoke) {
            Self::revoke(client, cx);
        }
        cx.delete_credentials(&server).detach();
        self.leave_server(cx);
        self.settings.forget_server(&server);
        self.settings.signed_in = false;
        self.settings.last_session = None;
        self.settings.save();
        self.route = Route::Home;
        if let Some(next) = self.settings.servers.first().map(|s| s.url.clone()) {
            self.switch_server(next.clone(), window, cx);
            self.store.update(cx, |store, cx| {
                store.toast(format!("Signed out of {}", api::host_of(&server)), Some(format!("Switched to {}.", api::host_of(&next))), false, cx)
            });
            return;
        }
        self.show_sign_in(None, window, cx);
    }

    fn remove_server(&mut self, url: String, window: &mut Window, cx: &mut Context<Self>) {
        if url == self.settings.server {
            self.sign_out(window, cx);
            return;
        }
        let revoke = self.settings.saved(&url).is_some_and(|s| s.token_origin == TokenOrigin::Browser);
        let read = cx.read_credentials(&url);
        let base = url.clone();
        cx.spawn(async move |this, cx| {
            if let Ok(Some((_, token))) = read.await {
                if revoke && !token.is_empty() {
                    let client = Client::new(&base, &String::from_utf8_lossy(&token));
                    this.update(cx, |_, cx| Self::revoke(client, cx)).ok();
                }
            }
            if let Ok(delete) = this.update(cx, |_, cx| cx.delete_credentials(&base)) {
                let _ = delete.await;
            }
        })
        .detach();
        self.settings.forget_server(&url);
        self.settings.save();
        self.store.update(cx, |store, cx| store.toast(format!("Removed {}", api::host_of(&url)), Some("Its sign-in was deleted from this computer.".into()), false, cx));
        cx.notify();
    }

    pub fn saved_servers(&self) -> &[crate::settings::SavedServer] {
        &self.settings.servers
    }

    pub fn current_server(&self) -> &str {
        &self.settings.server
    }

    fn open_server_switcher(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let items = self.server_items(true);
        self.show_palette(items, "Switch to a server…", window, cx);
    }

    fn server_items(&self, with_current: bool) -> Vec<PaletteItem> {
        let current = self.settings.server.clone();
        let mut items: Vec<PaletteItem> = self
            .settings
            .servers
            .iter()
            .filter(|s| with_current || s.url != current)
            .map(|s| {
                let host = api::host_of(&s.url);
                let login = if s.login.is_empty() { String::new() } else { format!("@{}", s.login) };
                PaletteItem {
                    label: if s.url == current { format!("{host} (this one)") } else { format!("Switch to {host}") }.into(),
                    detail: login.into(),
                    group: "Server",
                    shortcut: None,
                    command: Command::SwitchServer(s.url.clone()),
                }
            })
            .collect();
        items.push(PaletteItem { label: "Add a server…".into(), detail: "sign in to another ent server".into(), group: "Server", shortcut: None, command: Command::AddServer });
        items
    }

    fn open_terminal(&mut self, sandbox_id: Option<String>, cx: &mut Context<Self>) {
        let Some(sandbox) = sandbox_id.and_then(|id| self.store.read(cx).sandbox(&id).cloned()) else {
            self.store.update(cx, |store, cx| store.toast("Pick a sandbox first", None, false, cx));
            return;
        };
        let fallback = format!("/sandboxes/{}?tab=terminal", api::escape(&sandbox.name));
        let name = sandbox.name.clone();
        let task = cx.background_executor().spawn(async move { crate::terminal::open(&name) });
        let store = self.store.clone();
        cx.spawn(async move |_, cx| {
            let opened = task.await;
            store
                .update(cx, |store, cx| match opened {
                    Ok(how) => store.toast(format!("Opened a terminal in {}", sandbox.name), Some(how), false, cx),
                    Err(_) => {
                        store.open_dashboard(&fallback, cx);
                        store.toast("Opened the terminal in your browser", Some("Install the ent CLI to get a native terminal (ent ssh).".into()), false, cx);
                    }
                });
        })
        .detach();
    }

    fn open_palette(&mut self, previews_only: bool, window: &mut Window, cx: &mut Context<Self>) {
        if self.modal.as_ref().is_some_and(|modal| !matches!(modal, Modal::Palette(_))) {
            return;
        }
        let items = self.palette_items(previews_only, cx);
        let placeholder = if previews_only { "Open a preview…" } else { "Search sessions, sandboxes, commands and settings…" };
        self.show_palette(items, placeholder, window, cx);
    }

    fn show_palette(&mut self, items: Vec<PaletteItem>, placeholder: &str, window: &mut Window, cx: &mut Context<Self>) {
        let palette = cx.new(|cx| Palette::new(items, placeholder, window, cx));
        self._subscriptions.push(cx.subscribe_in(&palette, window, |this, _, event: &PaletteEvent, window, cx| match event {
            PaletteEvent::Run(command) => {
                this.close_modal(window, cx);
                this.run(command.clone(), window, cx);
            }
            PaletteEvent::Dismiss => this.close_modal(window, cx),
        }));
        let searchable: Vec<String> = {
            let store = self.store.read(cx);
            palette.read(cx).items().iter().map(|item| match &item.command {
                Command::OpenSetting(label) => crate::settings_page::SEARCHABLE.iter().find(|(l, _)| l == label).map(|(_, words)| words.to_string()).unwrap_or_default(),
                Command::OpenPage(page_ref) => page_ref.keywords.join(" ").to_lowercase(),
                Command::OpenSession(a, b) | Command::RestoreSession(a, b) => store
                    .session(a, b)
                    .map(|s| format!("{} {} {}", crate::plain::plain_text(&s.last_message), crate::inbox::prompt_summary(&s.last_prompt), s.cwd))
                    .unwrap_or_default(),
                _ => String::new(),
            }).collect()
        };
        palette.update(cx, |palette, cx| palette.set_search_text(searchable, cx));
        self.modal = Some(Modal::Palette(palette));
        cx.notify();
    }

    fn palette_items(&self, previews_only: bool, cx: &App) -> Vec<PaletteItem> {
        let store = self.store.read(cx);
        let mut items = Vec::new();
        let item = |group: &'static str, label: String, detail: String, shortcut: Option<&'static str>, command: Command| PaletteItem {
            label: label.into(),
            detail: detail.into(),
            group,
            shortcut,
            command,
        };
        if !previews_only {
            for session in store.needs_you() {
                items.push(item("Needs you", crate::inbox::title(session), session.sandbox_name.clone(), None, Command::OpenSession(session.sandbox_id.clone(), session.id.clone())));
            }
            let current = self.current_sandbox_id(cx);
            items.push(item("Command", "New Claude session".into(), String::new(), Some("alt-c"), Command::NewSession));
            items.push(item("Command", "New sandbox".into(), String::new(), Some("secondary-shift-n"), Command::NewSandbox));
            items.push(item("Command", "Sessions".into(), String::new(), Some("secondary-shift-h"), Command::Home));
            if store.sessions.iter().any(|s| crate::inbox::is_unread(store, s)) {
                items.push(item("Command", "Mark all read".into(), String::new(), None, Command::MarkAllRead));
            }
            items.push(item("Command", "Routines and reminders".into(), String::new(), Some("secondary-shift-r"), Command::Routines));
            items.push(item("Command", "All sandboxes".into(), String::new(), None, Command::Sandboxes));
            items.push(item("Command", "Templates".into(), String::new(), None, Command::Templates));
            items.push(item("Command", "Settings".into(), String::new(), Some("secondary-,"), Command::Settings));
            for page_ref in &store.ext_pages {
                items.push(item("Command", page_ref.title.clone(), "Settings".into(), None, Command::OpenPage(page_ref.clone())));
            }
            items.push(item("Command", "Jump to what needs you".into(), String::new(), Some("secondary-j"), Command::NextAttention));
            if let Route::Session(sandbox_id, session_id) = &self.route {
                if store.session(sandbox_id, session_id).is_some_and(|s| !s.archived) {
                    items.push(item("Session", "Archive this session".into(), "Stop Claude and hide this session from the list. Sending a message brings it back.".into(), None, Command::ArchiveSession(sandbox_id.clone(), session_id.clone())));
                }
                if store.session(sandbox_id, session_id).is_some_and(|s| matches!(crate::inbox::state(store, s), crate::inbox::State::Working | crate::inbox::State::Waiting)) {
                    items.push(item("Session", "Stop Claude".into(), String::new(), Some("secondary-."), Command::StopSession(sandbox_id.clone(), session_id.clone())));
                }
                if store.session(sandbox_id, session_id).is_some_and(|s| s.archived) {
                    items.push(item("Session", "Delete this session…".into(), String::new(), None, Command::DeleteSession(sandbox_id.clone(), session_id.clone())));
                }
                if let Some(session) = store.session(sandbox_id, session_id).filter(|s| s.running) {
                    let current_model = crate::models::choice(&session.model);
                    for option in crate::models::MODELS.iter().filter(|o| o.value != current_model) {
                        items.push(item("Session", format!("Switch this session to {}", option.label), String::new(), None, Command::SwitchModel(sandbox_id.clone(), session_id.clone(), option.value.to_string())));
                    }
                }
            }
            if let Some(sandbox) = current.and_then(|id| store.sandbox(&id)) {
                let name = sandbox.name.clone();
                items.push(item("Sandbox", format!("Open terminal in {name}"), String::new(), Some("secondary-t"), Command::OpenTerminal(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Show desktop of {name}"), String::new(), None, Command::OpenDesktop(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Open desktop of {name}"), "in your browser".into(), None, Command::OpenDesktopInBrowser(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Rename {name}"), String::new(), None, Command::RenameSandbox(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Fork {name}"), String::new(), None, Command::ForkSandbox(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Save {name} as a template"), String::new(), None, Command::SaveTemplate(sandbox.id.clone())));
                if sandbox.running() {
                    items.push(item("Sandbox", format!("Restart {name}"), String::new(), None, Command::RestartSandbox(sandbox.id.clone())));
                }
                items.push(item("Sandbox", format!("Delete {name}…"), String::new(), None, Command::DeleteSandbox(sandbox.id.clone())));
                if sandbox.running() {
                    items.push(item("Sandbox", format!("Stop {name}"), String::new(), None, Command::StopSandbox(sandbox.id.clone())));
                } else if !sandbox.busy() {
                    items.push(item("Sandbox", format!("Start {name}"), String::new(), None, Command::StartSandbox(sandbox.id.clone())));
                }
            }
            items.push(item("Command", "Toggle light and dark theme".into(), String::new(), Some("secondary-shift-t"), Command::ToggleTheme));
            items.push(item("Command", "Theme: follow the system".into(), String::new(), None, Command::SystemTheme));
            items.push(item("Command", "Toggle sidebar".into(), String::new(), Some("secondary-b"), Command::ToggleSidebar));
            items.push(item("Command", "Refresh".into(), String::new(), Some("secondary-r"), Command::Refresh));
            items.push(item("Command", "Open the web dashboard".into(), String::new(), None, Command::OpenDashboard));
            items.push(item("Command", "Check for updates".into(), format!("on {}", crate::updater::BUILD), None, Command::CheckForUpdates));
            if store.update == crate::store::UpdateState::Ready {
                items.push(item("Command", "Restart to update".into(), String::new(), None, Command::RestartToUpdate));
            }
            items.extend(self.server_items(false));
            items.push(item("Command", "Sign out".into(), store.server.clone(), None, Command::SignOut));
            items.push(item("Command", "Quit".into(), String::new(), Some("secondary-q"), Command::Quit));
        }
        for sandbox in &store.sandboxes {
            for port in sandbox.ports() {
                items.push(item(
                    "Preview",
                    format!("{} :{}", sandbox.name, port.port),
                    if port.public { "public link".into() } else { "private link".into() },
                    None,
                    Command::OpenPreview(sandbox.id.clone(), port.port),
                ));
            }
            if let Some(listening) = store.listening.get(&sandbox.id) {
                for port in listening.iter().filter(|l| !sandbox.ports().iter().any(|p| p.port == l.port)) {
                    items.push(item("Preview", format!("{} :{}", sandbox.name, port.port), port.process.clone(), None, Command::OpenPreview(sandbox.id.clone(), port.port)));
                }
            }
        }
        if previews_only {
            return items;
        }
        for sandbox in &store.sandboxes {
            items.push(item("Sandbox", sandbox.name.clone(), sandbox.state.clone(), None, Command::OpenSandbox(sandbox.id.clone())));
        }
        let current = self.current_key();
        let recent: Vec<&crate::api::Session> = store.recent_sessions().into_iter().filter(|s| Some(crate::inbox::key(s)) != current).collect();
        for (index, session) in recent.into_iter().enumerate() {
            let meta = if session.cwd.is_empty() { session.sandbox_name.clone() } else { format!("{} · {}", session.sandbox_name, crate::ui::short_path(&session.cwd)) };
            let shortcut = ["alt-1", "alt-2", "alt-3", "alt-4", "alt-5", "alt-6", "alt-7", "alt-8", "alt-9"].get(index).copied();
            items.push(item("Session", crate::inbox::title(session), meta, shortcut, Command::OpenSession(session.sandbox_id.clone(), session.id.clone())));
        }
        for session in store.sessions.iter().filter(|s| s.archived) {
            items.push(item("Archived", format!("Restore {}", crate::inbox::title(session)), format!("{} · {}", session.sandbox_name, crate::time::ago(&session.updated_at)), None, Command::RestoreSession(session.sandbox_id.clone(), session.id.clone())));
        }
        for template in store.templates.iter().filter(|t| t.state == "ready") {
            items.push(item("Template", format!("New sandbox from {}", template.name), format!("v{}", template.version), None, Command::NewFromTemplate(template.name.clone())));
        }
        for routine in &store.routines {
            items.push(item("Routine", format!("Run {}", routine.display_name()), routine.describe.clone(), None, Command::RunRoutine(routine.id.clone())));
        }
        for (label, _) in crate::settings_page::SEARCHABLE {
            items.push(item(crate::palette::SEARCHED_ONLY, label.to_string(), "Settings".into(), None, Command::OpenSetting(label.to_string())));
        }
        items
    }

    pub fn run(&mut self, command: Command, window: &mut Window, cx: &mut Context<Self>) {
        match command {
            Command::NewSession => self.open_new_session(window, cx),
            Command::NewSandbox => self.open_new_sandbox(window, cx),
            Command::Home => self.navigate(Route::Home, window, cx),
            Command::Routines => self.navigate(Route::Routines, window, cx),
            Command::ToggleTheme => self.toggle_theme(window, cx),
            Command::SystemTheme => self.set_theme(ThemeChoice::System, window, cx),
            Command::ToggleSidebar => {
                self.settings.sidebar_hidden = !self.settings.sidebar_hidden;
                self.settings.save();
                cx.notify();
            }
            Command::Refresh => {
                self.store.update(cx, |store, cx| {
                    store.reload(cx);
                    store.toast("Refreshed", None, false, cx);
                });
            }
            Command::SignOut => self.sign_out(window, cx),
            Command::SwitchServer(url) => self.switch_server(url, window, cx),
            Command::AddServer => self.add_server(window, cx),
            Command::RemoveServer(url) => self.remove_server(url, window, cx),
            Command::NextAttention => self.next_attention(window, cx),
            Command::OpenSession(a, b) => self.open_session(a, b, window, cx),
            Command::OpenSandbox(id) => self.navigate(Route::Sandbox(id), window, cx),
            Command::OpenRoutine(id) => self.navigate(Route::Routine(id), window, cx),
            Command::StartSandbox(id) => self.store.update(cx, |store, cx| store.start_sandbox(id, cx)),
            Command::StopSandbox(id) => self.confirm_power(id, false, window, cx),
            Command::RenameSandbox(id) => self.open_rename(id, window, cx),
            Command::OpenTerminal(id) => self.open_terminal(Some(id), cx),
            Command::OpenDesktop(id) => self.navigate(Route::Desktop(id), window, cx),
            Command::OpenDesktopInBrowser(id) => {
                if let Some(name) = self.store.read(cx).sandbox(&id).map(|s| s.name.clone()) {
                    self.store.update(cx, |store, cx| store.open_dashboard(&crate::store::desktop_path(&name), cx));
                }
            }
            Command::OpenPreview(id, port) => self.store.update(cx, |store, cx| store.open_port(id, port, cx)),
            Command::ArchiveSession(sandbox_id, session_id) => {
                if self.route == Route::Session(sandbox_id.clone(), session_id.clone()) {
                    self.navigate(Route::Home, window, cx);
                }
                self.store.update(cx, |store, cx| store.archive_session(sandbox_id, session_id, true, cx));
            }
            Command::MarkAllRead => self.store.update(cx, |store, cx| store.mark_all_read(cx)),
            Command::StopSession(sandbox_id, session_id) => self.store.update(cx, |store, cx| store.interrupt_session(sandbox_id, session_id, cx)),
            Command::DeleteSession(sandbox_id, session_id) => self.confirm_delete_session(sandbox_id, session_id, window, cx),
            Command::RestoreSession(sandbox_id, session_id) => {
                self.store.update(cx, |store, cx| store.archive_session(sandbox_id.clone(), session_id.clone(), false, cx));
                self.open_session(sandbox_id, session_id, window, cx);
            }
            Command::SwitchModel(sandbox_id, session_id, model) => {
                self.store.update(cx, |store, cx| store.switch_model(sandbox_id, session_id, model, cx));
            }
            Command::RunRoutine(id) => self.store.update(cx, |store, cx| store.run_routine(id, cx)),
            Command::Sandboxes => self.navigate(Route::Sandboxes, window, cx),
            Command::Templates => self.navigate(Route::Templates, window, cx),
            Command::Settings => self.navigate(Route::Settings, window, cx),
            Command::OpenSetting(label) => {
                if self.route != Route::Settings {
                    self.navigate(Route::Settings, window, cx);
                }
                let page = self.settings_page_entity(window, cx);
                page.update(cx, |page, cx| page.show_section(&label, window, cx));
            }
            Command::OpenPage(page_ref) => self.open_ext_page(page_ref, window, cx),
            Command::ForkSandbox(id) => self.open_fork(id, window, cx),
            Command::RestartSandbox(id) => self.confirm_power(id, true, window, cx),
            Command::DeleteSandbox(id) => self.open_delete_sandbox(id, window, cx),
            Command::SaveTemplate(id) => self.open_save_template(id, window, cx),
            Command::NewFromTemplate(template) => self.open_single(crate::dialogs::Kind::FromTemplate { template }, "Name (optional)", "", window, cx),
            Command::OpenDashboard => {
                self.store.update(cx, |store, cx| store.open_dashboard("/", cx));
            }
            Command::Quit => cx.quit(),
            Command::CheckForUpdates => {
                self.store.update(cx, |store, cx| store.check_for_update(true, cx)).detach();
            }
            Command::RestartToUpdate => {
                if crate::updater::relaunch() {
                    cx.quit();
                }
            }
        }
    }

    pub(crate) fn open_dialog(&mut self, dialog: Entity<Dialog>, window: &mut Window, cx: &mut Context<Self>) {
        self._subscriptions.push(cx.subscribe_in(&dialog, window, |this, _, event: &DialogEvent, window, cx| {
            match event {
                DialogEvent::Rename { sandbox_id, name } => {
                    let (id, name) = (sandbox_id.clone(), name.clone());
                    this.store.update(cx, |store, cx| store.rename_sandbox(id, name, cx));
                }
                DialogEvent::Fork { sandbox_id, name } => {
                    let (id, name) = (sandbox_id.clone(), name.clone());
                    let workspace = cx.entity().downgrade();
                    this.store.update(cx, |store, cx| {
                        store.fork_sandbox(id, name, cx, move |_, sandbox, cx| {
                            workspace
                                .update(cx, |this, cx| {
                                    this.route = Route::Sandbox(sandbox.id.clone());
                                    cx.notify();
                                })
                                .ok();
                        })
                    });
                }
                DialogEvent::Power { sandbox_id, restart } => {
                    let id = sandbox_id.clone();
                    if *restart {
                        this.store.update(cx, |store, cx| store.restart_sandbox(id, cx));
                    } else {
                        this.store.update(cx, |store, cx| store.stop_sandbox(id, cx));
                    }
                }
                DialogEvent::Delete { sandbox_id } => {
                    let id = sandbox_id.clone();
                    if this.route == Route::Sandbox(id.clone()) {
                        this.route = Route::Sandboxes;
                    }
                    this.views.retain(|v| v.read(cx).sandbox_id != id);
                    this.store.update(cx, |store, cx| store.delete_sandbox(id, cx));
                }
                DialogEvent::FromTemplate { template, name } => {
                    let (template, name) = (template.clone(), name.clone());
                    let workspace = cx.entity().downgrade();
                    this.store.update(cx, |store, cx| {
                        store.create_from_template(template, name, cx, move |_, sandbox, cx| {
                            workspace
                                .update(cx, |this, cx| {
                                    this.route = Route::Sandbox(sandbox.id.clone());
                                    cx.notify();
                                })
                                .ok();
                        })
                    });
                }
                DialogEvent::Confirmed => {
                    this.close_modal(window, cx);
                    match this.pending_confirm.take() {
                        Some(confirm) => confirm(this, window, cx),
                        None => this.confirm_ext_action(window, cx),
                    }
                    return;
                }
                DialogEvent::Dismiss => this.pending_confirm = None,
            }
            this.close_modal(window, cx);
        }));
        self.modal = Some(Modal::Dialog(dialog));
        cx.notify();
    }

    fn remember_model(&mut self, model: &str) {
        self.settings.last_model = Some(model.to_string());
        self.settings.save();
    }

    fn start_request(&mut self, request: SessionRequest, cx: &mut Context<Self>) {
        self.remember_model(&request.model);
        if let Some(id) = request.target.sandbox_id() {
            self.settings.last_sandbox = Some(id.to_string());
            self.settings.folders.insert(id.to_string(), request.cwd.clone());
            while self.settings.folders.len() > 12 {
                let Some(first) = self.settings.folders.keys().find(|k| k.as_str() != id).cloned() else { break };
                self.settings.folders.remove(&first);
            }
            self.settings.save();
        }
        if self.route == Route::NewSession {
            self.starting = Some(request.prompt.clone());
        }
        self.store.update(cx, |store, cx| store.start_session(request, cx));
    }

    fn open_new_session(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let preferred = match &self.route {
            Route::Sandbox(id) | Route::Session(id, _) | Route::Desktop(id) => Some(id.clone()),
            _ => None,
        };
        self.starting = None;
        let remembered = remembered_from(&self.settings);
        let store = self.store.clone();
        let composer = cx.new(|cx| crate::new_session::NewSession::new(store, remembered, preferred, true, window, cx));
        self._subscriptions.push(cx.subscribe_in(&composer, window, |this: &mut Self, _, event: &crate::new_session::NewSessionEvent, window, cx| match event {
            crate::new_session::NewSessionEvent::Start(request) => this.start_request(request.clone(), cx),
            crate::new_session::NewSessionEvent::GoSandboxes => this.navigate(Route::Sandboxes, window, cx),
            crate::new_session::NewSessionEvent::Cancel => this.focus_handle.focus(window, cx),
        }));
        composer.focus_handle(cx).focus(window, cx);
        self.new_session = Some(composer);
        self.route = Route::NewSession;
        self.stats_task = None;
        cx.notify();
    }

    fn notify_changes(&mut self, window: &Window, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        if !store.loaded {
            return;
        }
        let revision = store.revision;
        if self.marks.as_ref().is_some_and(|(seen, _)| *seen == revision) {
            return;
        }
        let watching = window.is_window_active().then(|| self.current_key()).flatten();
        let mut marks = std::collections::HashMap::new();
        let mut alerts: Vec<(String, String)> = Vec::new();
        for session in store.sessions.iter().filter(|s| !s.archived) {
            let key = crate::inbox::key(session);
            let state = crate::inbox::state(store, session);
            let mark = crate::notify::SessionMark { needs_you: state == crate::inbox::State::Waiting, working: state == crate::inbox::State::Working || session.starting };
            if let Some(before) = self.marks.as_ref().and_then(|(_, old)| old.get(&key)) {
                if let Some(alert) = crate::notify::alert_for(*before, mark).filter(|_| watching.as_ref() != Some(&key)) {
                    let title = if session.title.trim().is_empty() { format!("Claude in {}", session.sandbox_name) } else { crate::inbox::title(session) };
                    let (what, detail) = match alert {
                        crate::notify::Alert::NeedsYou => ("needs you", if session.waiting_for.trim().is_empty() { crate::inbox::preview(store, session) } else { session.waiting_for.clone() }),
                        crate::notify::Alert::Finished => ("finished", crate::plain::plain_text(&session.last_message)),
                    };
                    alerts.push((title, crate::notify::body(what, &session.sandbox_name, &detail)));
                }
            }
            marks.insert(key, mark);
        }
        let logins: HashSet<String> = store.logins.iter().map(|l| l.id.clone()).collect();
        let payments: HashSet<String> = store.app_requests.iter().filter(|r| r.kind == "pay" && r.open()).map(|r| r.id.clone()).collect();
        if let Some(known) = &self.known_logins {
            for login in store.logins.iter().filter(|l| !known.contains(&l.id)) {
                alerts.push((format!("Sign in to {}", login.site), crate::notify::body("needs you to sign in", &login.sandbox_name, &login.reason)));
            }
        }
        if let Some(known) = &self.known_payments {
            for request in store.app_requests.iter().filter(|r| payments.contains(&r.id) && !known.contains(&r.id)) {
                alerts.push((format!("Pay for {}", request.app_name), crate::notify::body(&format!("needs you to pay for {}", request.app_name), &request.sandbox_name, &request.reason)));
            }
        }
        self.known_logins = Some(logins);
        self.known_payments = Some(payments);
        let first = self.marks.is_none();
        self.marks = Some((revision, marks));
        if first || self.settings.quiet {
            return;
        }
        for (title, body) in alerts.into_iter().take(3) {
            crate::notify::send(&title, &body);
        }
    }

    pub fn settings_sort_by_opened(&self) -> bool {
        self.settings.sort_by_opened
    }

    pub fn set_sort_by_opened(&mut self, opened: bool, cx: &mut Context<Self>) {
        self.settings.sort_by_opened = opened;
        self.settings.save();
        cx.notify();
    }

    pub fn quiet(&self) -> bool {
        self.settings.quiet
    }

    pub fn set_quiet(&mut self, quiet: bool, cx: &mut Context<Self>) {
        self.settings.quiet = quiet;
        self.settings.save();
        cx.notify();
    }

    fn confirm_power(&mut self, sandbox_id: String, restart: bool, window: &mut Window, cx: &mut Context<Self>) {
        let name = self.store.read(cx).sandboxes.iter().find(|s| s.id == sandbox_id).map(|s| s.name.clone()).unwrap_or_else(|| "this sandbox".into());
        let dialog = cx.new(|cx| Dialog::power(sandbox_id, name, restart, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn open_new_sandbox(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let store = self.store.clone();
        let dialog = cx.new(|cx| NewSandboxDialog::new(store, None, window, cx));
        self._subscriptions.push(cx.subscribe_in(&dialog, window, |this, _, event: &NewSandboxEvent, window, cx| {
            if let NewSandboxEvent::Created(sandbox) = event {
                this.route = Route::Sandbox(sandbox.id.clone());
            }
            this.close_modal(window, cx);
        }));
        self.modal = Some(Modal::NewSandbox(dialog));
        cx.notify();
    }

    pub fn open_single(&mut self, kind: crate::dialogs::Kind, placeholder: &str, initial: &str, window: &mut Window, cx: &mut Context<Self>) {
        let placeholder = placeholder.to_string();
        let initial = initial.to_string();
        let dialog = cx.new(|cx| Dialog::single(kind, &placeholder, &initial, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn open_rename(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        let name = self.store.read(cx).sandbox(&id).map(|s| s.name.clone()).unwrap_or_default();
        let dialog = cx.new(|cx| Dialog::rename(id, &name, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    pub fn open_modal_view(&mut self, view: gpui::AnyView, focus: FocusHandle, window: &mut Window, cx: &mut Context<Self>) {
        focus.focus(window, cx);
        self.modal = Some(Modal::View(view));
        cx.notify();
    }

    pub fn dismiss_modal(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.close_modal(window, cx);
    }

    fn modal_saving(&self, cx: &App) -> bool {
        match &self.modal {
            Some(Modal::NewSandbox(dialog)) => dialog.read(cx).saving(),
            Some(Modal::View(view)) => view.clone().downcast::<crate::routine_form::RoutineForm>().is_ok_and(|form| form.read(cx).saving()),
            _ => false,
        }
    }

    fn close_modal(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.modal.take().is_some() {
            match self.current_view(cx) {
                Some(view) => focus_composer(&view, window, cx),
                None => self.focus_handle.focus(window, cx),
            }
            cx.notify();
        }
    }

    fn render_sidebar_rows(&mut self, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let current = self.current_key();
        let mut out = Vec::with_capacity(self.rows.len());
        for (index, row) in self.rows.clone().into_iter().enumerate() {
            let selected = Self::row_route(&row).as_ref() == Some(&self.route);
            let element = match &row {
                Row::Label(label) => div()
                    .h(px(ROW_HEIGHT))
                    .px_2()
                    .pt_3()
                    .flex()
                    .items_center()
                    .child(ui::section_label(*label, cx))
                    .into_any_element(),
                Row::Empty(text) => div().py_2().px_2().text_size(px(12.5)).text_color(theme.faint).child(*text).into_any_element(),
                Row::More(hidden) => div()
                    .id("sidebar-more")
                    .px_2()
                    .pt_0p5()
                    .pb_1()
                    .text_size(px(12.))
                    .text_color(theme.faint)
                    .cursor_pointer()
                    .hover(|s| s.text_color(theme.muted))
                    .child(format!("{hidden} more"))
                    .on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Home, window, cx)))
                    .into_any_element(),
                Row::Inbox(key, _) | Row::Recent(key) => {
                    let child = matches!(row, Row::Inbox(_, true));
                    let Some(session) = store.session(&key.0, &key.1) else { continue };
                    let mut shown = session.clone();
                    if current.as_ref() == Some(key) {
                        shown.unread = false;
                    }
                    let mark = crate::inbox::mark(store, &shown);
                    let lead = match mark {
                        crate::inbox::Mark::Waiting => "Needs your input · ",
                        crate::inbox::Mark::Unread => "New reply · ",
                        _ => "",
                    };
                    let meta = if !child && !session.cwd.is_empty() {
                        format!("{lead}{} · {}", session.sandbox_name, ui::short_path(&session.cwd))
                    } else {
                        format!("{lead}{}", session.sandbox_name)
                    };
                    let route = Route::Session(key.0.clone(), key.1.clone());
                    div()
                        .id(("sidebar-session", index))
                        .h(px(SESSION_ROW_HEIGHT))
                        .w_full()
                        .min_w_0()
                        .px_2()
                        .when(child, |d| d.pl(px(22.)))
                        .flex()
                        .items_center()
                        .gap_2()
                        .rounded(px(6.))
                        .cursor_pointer()
                        .when(selected, |d| d.bg(theme.selected))
                        .when(!selected, |d| d.hover(|s| s.bg(theme.hover)))
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(crate::sessions_page::sidebar_mark(SharedString::from(format!("sidebar-mark-{index}")), mark, &theme))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .flex_col()
                                .child(
                                    div()
                                        .truncate()
                                        .text_size(px(13.))
                                        .text_color(if mark == crate::inbox::Mark::Idle && !selected { theme.muted } else { theme.text })
                                        .when(mark == crate::inbox::Mark::Unread, |d| d.font_weight(FontWeight::SEMIBOLD))
                                        .when(mark != crate::inbox::Mark::Unread, |d| d.font_weight(FontWeight::MEDIUM))
                                        .child(crate::inbox::title(session)),
                                )
                                .child(div().truncate().text_size(px(11.5)).text_color(theme.faint).child(meta)),
                        )
                        .into_any_element()
                }
                Row::Toggle(_, marks, open, family) => {
                    let count = marks.len();
                    let urgent = crate::inbox::most_urgent(marks.iter().copied());
                    let color = match urgent {
                        crate::inbox::Mark::Waiting => theme.warning,
                        crate::inbox::Mark::Working | crate::inbox::Mark::Unread => theme.link,
                        crate::inbox::Mark::Idle => theme.muted,
                    };
                    let family = family.clone();
                    let tip: SharedString = if *open { "Fold the sessions this one started".into() } else { format!("{count} session{} started from this one", if count == 1 { "" } else { "s" }).into() };
                    div()
                        .pl(px(30.))
                        .h(px(22.))
                        .flex()
                        .items_center()
                        .child(
                            div()
                                .id(("sidebar-family", index))
                                .px_1p5()
                                .h(px(18.))
                                .flex()
                                .items_center()
                                .rounded(px(5.))
                                .bg(theme.field)
                                .text_size(px(11.))
                                .font_weight(FontWeight::MEDIUM)
                                .text_color(color)
                                .cursor_pointer()
                                .hover(|s| s.bg(theme.hover))
                                .tooltip(move |_, cx| cx.new(|_| OwnedTip(tip.clone())).into())
                                .on_click(cx.listener(move |this, _, _, cx| this.toggle_sidebar_family(family.clone(), cx)))
                                .child(if *open { "Hide".to_string() } else { format!("+{count}") }),
                        )
                        .into_any_element()
                }
                Row::Login(id) => {
                    let Some(login) = store.logins.iter().find(|l| &l.id == id).cloned() else { continue };
                    let route = Route::Sandbox(login.sandbox_id.clone());
                    div()
                        .id(("sidebar-login", index))
                        .h(px(SESSION_ROW_HEIGHT))
                        .w_full()
                        .px_2()
                        .flex()
                        .items_center()
                        .gap_2()
                        .rounded(px(6.))
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover))
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(div().flex_none().size(px(14.)).flex().items_center().justify_center().child(ui::icon(Icon::Key, 12., theme.warning)))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .flex_col()
                                .child(div().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(format!("Sign in to {}", login.site)))
                                .child(div().truncate().text_size(px(11.5)).text_color(theme.faint).child(format!("Needs your input · {}", login.sandbox_name))),
                        )
                        .into_any_element()
                }
            };
            out.push(div().w_full().px_2p5().child(element).into_any_element());
        }
        out
    }

    fn render_sidebar(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        self.rebuild_rows(cx);
        let rows = self.render_sidebar_rows(cx);
        let store = self.store.read(cx);
        let attention = store.attention_count_at(self.current_key().as_ref());
        let (link_color, link_label): (gpui::Hsla, String) = match &store.link {
            Link::Live => (theme.success, "Live".into()),
            Link::Connecting => (theme.warning, "Connecting…".into()),
            Link::Retrying { attempt, .. } => (theme.danger, format!("Reconnecting ({attempt})")),
            Link::Idle => (theme.faint, "Offline".into()),
        };
        let link_detail = match &store.link {
            Link::Retrying { error, .. } => Some(error.clone()),
            _ => store.load_error.clone(),
        };
        let host = api::host_of(&store.server);
        let login = store.me.as_ref().map(|me| me.login.clone()).filter(|l| !l.is_empty());
        let update = store.update.clone();
        let sessions_selected = self.route == Route::Home;
        let alt_held = window.modifiers().alt;
        let version: SharedString = format!("v{}-{}", env!("CARGO_PKG_VERSION"), crate::updater::BUILD.chars().take(7).collect::<String>()).into();
        let version_tip: SharedString = crate::updater::version_label().into();
        let badge = (attention > 0).then(|| if attention > 9 { "9+".to_string() } else { attention.to_string() });
        let badge_tip: SharedString = format!("{attention} {} you: a question to answer or a reply to read", if attention == 1 { "session needs" } else { "sessions need" }).into();
        let new_tip: SharedString = format!("New session ({})", ui::shortcut_label("alt-c")).into();
        div()
            .flex_none()
            .w(px(SIDEBAR_WIDTH))
            .h_full()
            .flex()
            .flex_col()
            .bg(theme.sidebar)
            .border_r_1()
            .border_color(theme.border)
            .when(crate::theme::MAC, |d| {
                d.child(div().id("sidebar-toolbar").h(px(TOOLBAR_HEIGHT)).flex_none().on_click(|event, window, _| {
                    if event.click_count() == 2 {
                        window.titlebar_double_click();
                    }
                }))
            })
            .child(
                div()
                    .id("sidebar-brand")
                    .flex_none()
                    .mx_2p5()
                    .px_2()
                    .pt(px(if crate::theme::MAC { 0. } else { 14. }))
                    .pb_2()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .cursor_pointer()
                    .on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Home, window, cx)))
                    .child(ui::icon(Icon::Logo, 20., theme.text))
                    .child(div().text_size(px(17.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("ent")),
            )
            .child(
                div()
                    .px_2p5()
                    .pb_1()
                    .flex()
                    .flex_col()
                    .gap_px()
                    .child(
                        nav_row("nav-sessions", Icon::Message, "Sessions", sessions_selected, &theme)
                            .on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Home, window, cx)))
                            .when_some(badge, |d, badge| {
                                d.child(
                                    div()
                                        .id("nav-badge")
                                        .min_w(px(18.))
                                        .h(px(18.))
                                        .px(px(5.))
                                        .flex()
                                        .items_center()
                                        .justify_center()
                                        .rounded_full()
                                        .bg(theme.link.opacity(0.14))
                                        .text_color(theme.link)
                                        .text_size(px(11.))
                                        .font_weight(FontWeight::SEMIBOLD)
                                        .tooltip(move |_, cx| cx.new(|_| OwnedTip(badge_tip.clone())).into())
                                        .child(badge),
                                )
                            })
                            .child(
                                div()
                                    .id("nav-new-session")
                                    .flex_none()
                                    .h(px(22.))
                                    .px_1()
                                    .flex()
                                    .items_center()
                                    .gap_1()
                                    .rounded(px(5.))
                                    .cursor_pointer()
                                    .hover(|s| s.bg(theme.hover))
                                    .tooltip(move |_, cx| cx.new(|_| OwnedTip(new_tip.clone())).into())
                                    .on_click(cx.listener(|this, _, window, cx| {
                                        cx.stop_propagation();
                                        this.open_new_session(window, cx)
                                    }))
                                    .child(div().invisible().group_hover("nav-sessions-group", |s| s.visible()).when(alt_held, |d| d.visible()).child(ui::kbd("alt-c", cx)))
                                    .child(ui::icon(Icon::Plus, 14., theme.muted)),
                            ),
                    )
                    .child(nav_row("nav-sandboxes", Icon::Sandbox, "Sandboxes", matches!(self.route, Route::Sandboxes | Route::Sandbox(_) | Route::Desktop(_)), &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Sandboxes, window, cx))))
                    .child(nav_row("nav-routines", Icon::Repeat, "Routines", matches!(self.route, Route::Routines | Route::Routine(_)), &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Routines, window, cx))))
                    .child(nav_row("nav-templates", Icon::Template, "Templates", self.route == Route::Templates, &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Templates, window, cx))))
                    .child(nav_row("nav-settings", Icon::Settings, "Settings", matches!(self.route, Route::Settings | Route::ExtPage(..)), &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Settings, window, cx)))),
            )
            .child(div().mx_4().my_1().h(px(1.)).bg(theme.border))
            .child(
                div()
                    .id("sidebar-sessions")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .track_scroll(&self.sidebar_scroll)
                    .pb_2()
                    .flex()
                    .flex_col()
                    .children(rows),
            )
            .when(update == UpdateState::Ready, |d| {
                d.child(
                    div().px_2p5().pb_2().child(
                        ui::button("restart-update", "Restart to update").small().primary().full_width().on_click(cx.listener(|this, _, window, cx| this.run(Command::RestartToUpdate, window, cx))),
                    ),
                )
            })
            .when_some(if let UpdateState::Available(url) = update.clone() { Some(url) } else { None }, |d, url| {
                d.child(div().px_2p5().pb_2().child(ui::button("download-update", "Download the update").small().full_width().on_click(move |_, _, cx| cx.open_url(&url))))
            })
            .child(
                div()
                    .flex_none()
                    .border_t_1()
                    .border_color(theme.border)
                    .px_2p5()
                    .pt_1p5()
                    .flex()
                    .flex_col()
                    .gap_px()
                    .child(
                        nav_row("nav-docs", Icon::Book, "Docs", false, &theme)
                            .on_click(|_, _, cx| cx.open_url(DOCS_URL))
                            .child(ui::icon(Icon::External, 12., theme.faint)),
                    )
                    .when_some(login, |d, login| {
                        let tip: SharedString = format!("Signed in as {login}").into();
                        d.child(
                            div()
                                .id("sidebar-user")
                                .h(px(34.))
                                .px_2()
                                .flex()
                                .items_center()
                                .gap_2p5()
                                .rounded(px(6.))
                                .cursor_pointer()
                                .hover(|s| s.bg(theme.hover))
                                .tooltip(move |_, cx| cx.new(|_| OwnedTip(tip.clone())).into())
                                .on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Settings, window, cx)))
                                .child(
                                    div()
                                        .flex_none()
                                        .size(px(22.))
                                        .rounded_full()
                                        .bg(theme.field)
                                        .flex()
                                        .items_center()
                                        .justify_center()
                                        .text_size(px(10.))
                                        .font_weight(FontWeight::SEMIBOLD)
                                        .text_color(theme.muted)
                                        .child(login.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_else(|| "?".into())),
                                )
                                .child(div().flex_1().min_w_0().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(login)),
                        )
                    }),
            )
            .child(
                div()
                    .id("sidebar-footer")
                    .flex_none()
                    .h(px(36.))
                    .mt_1()
                    .px_4()
                    .flex()
                    .items_center()
                    .gap_2()
                    .border_t_1()
                    .border_color(theme.border)
                    .text_size(px(12.))
                    .text_color(theme.muted)
                    .child(ui::dot(link_color))
                    .child(div().flex_none().child(link_label))
                    .child(
                        div()
                            .id("sidebar-version")
                            .flex_none()
                            .text_color(theme.faint)
                            .font_family(crate::theme::MONO_FONT)
                            .text_size(px(11.))
                            .tooltip(move |_, cx| cx.new(|_| OwnedTip(version_tip.clone())).into())
                            .child(version),
                    )
                    .child(
                        div()
                            .id("sidebar-server")
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_right()
                            .text_color(theme.faint)
                            .cursor_pointer()
                            .hover(|s| s.text_color(theme.muted))
                            .tooltip(|_, cx| cx.new(|_| Tip("Switch server")).into())
                            .on_click(cx.listener(|this, _, window, cx| this.open_server_switcher(window, cx)))
                            .child(link_detail.unwrap_or(host)),
                    )
                    .child(
                        ui::icon_button("sidebar-sign-out", Icon::Logout, &theme)
                            .tooltip(|_, cx| cx.new(|_| Tip("Sign out")).into())
                            .on_click(cx.listener(|this, _, window, cx| this.confirm_sign_out(window, cx))),
                    ),
            )
            .into_any_element()
    }

    fn confirm_sign_out(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.pending_confirm = Some(Box::new(|this: &mut Workspace, window: &mut Window, cx: &mut Context<Workspace>| this.sign_out(window, cx)));
        let dialog = cx.new(|cx| Dialog::confirm_action("Sign out?".into(), "You will need to sign in again to use this app, and it stops getting notifications.".into(), "Sign out".into(), false, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn render_toast(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let theme = *cx.theme();
        let toast = self.store.read(cx).toast.clone()?;
        let store = self.store.clone();
        Some(
            div()
                .absolute()
                .top(px(TOOLBAR_HEIGHT + 8.))
                .w_full()
                .flex()
                .justify_end()
                .px_4()
                .child(
                    div()
                        .id("toast")
                        .max_w(px(360.))
                        .rounded(px(12.))
                        .border_1()
                        .border_color(theme.border)
                        .bg(theme.elevated)
                        .shadow_lg()
                        .px_3p5()
                        .py_2p5()
                        .flex()
                        .gap_2p5()
                        .cursor_pointer()
                        .on_click(move |_, _, cx| store.update(cx, |store, cx| store.dismiss_toast(cx)))
                        .child(div().pt_0p5().child(ui::icon(if toast.error { Icon::X } else { Icon::Check }, 15., if toast.error { theme.danger } else { theme.success })))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .flex_col()
                                .gap_0p5()
                                .child(div().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(toast.title))
                                .when_some(toast.detail, |d, detail| d.child(div().text_size(px(12.)).line_height(px(17.)).text_color(theme.muted).child(detail)))
                                .when_some(toast.link, |d, link| {
                                    let href = link.href.clone();
                                    d.child(div().pt_1p5().child(ui::button("toast-link", link.label).small().on_click(cx.listener(move |this, _, window, cx| {
                                        this.store.update(cx, |store, cx| store.dismiss_toast(cx));
                                        this.open_server_link(&href, window, cx);
                                    }))))
                                }),
                        ),
                )
                .into_any_element(),
        )
    }

    fn render_main(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        if !matches!(self.route, Route::Desktop(_)) && !self.sandbox_ui.shows_desktop(&self.route) {
            self.desktop = None;
        }
        match self.route.clone() {
            Route::Session(..) => match self.current_view(cx) {
                Some(view) => view.into_any_element(),
                None => {
                    self.route = Route::Home;
                    self.render_sessions(window, cx).into_any_element()
                }
            },
            Route::Home => self.render_sessions(window, cx).into_any_element(),
            Route::NewSession => self.render_new_session(window, cx).into_any_element(),
            Route::Sandbox(id) => self.render_sandbox(&id, window, cx).into_any_element(),
            Route::Routines => self.render_routines(window, cx).into_any_element(),
            Route::Sandboxes => self.render_sandboxes(window, cx).into_any_element(),
            Route::Templates => self.render_templates(window, cx).into_any_element(),
            Route::Settings => self.render_settings(window, cx).into_any_element(),
            Route::ExtPage(extension, id) => self.render_ext_page(&extension, &id, window, cx),
            Route::Desktop(id) => self.render_desktop(&id, window, cx),
            Route::Routine(id) => self.render_routine(&id, window, cx),
        }
    }
}

fn focus_composer(view: &Entity<SessionView>, window: &mut Window, cx: &mut App) {
    let handle = view.read(cx).composer().read(cx).focus_handle(cx);
    handle.focus(window, cx);
}

fn nav_row(id: &'static str, which: Icon, label: &'static str, selected: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let group: SharedString = format!("{id}-group").into();
    div()
        .id(id)
        .group(group)
        .h(px(ROW_HEIGHT))
        .px_2()
        .flex()
        .items_center()
        .gap_2p5()
        .rounded(px(6.))
        .text_size(px(13.))
        .cursor_pointer()
        .text_color(if selected { theme.text } else { theme.muted })
        .when(selected, |d| d.bg(theme.selected).font_weight(FontWeight::MEDIUM))
        .when(!selected, |d| d.hover(|s| s.bg(theme.hover).text_color(theme.text)))
        .child(ui::icon(which, 15., if selected { theme.text } else { theme.muted }))
        .child(div().flex_1().child(label))
}

pub struct OwnedTip(pub SharedString);

impl Render for OwnedTip {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        Tip::bubble(self.0.clone(), cx)
    }
}

fn remembered_from(settings: &Settings) -> crate::new_session::Remembered {
    crate::new_session::Remembered {
        sandbox: settings.last_sandbox.clone().or_else(|| settings.last_session.as_ref().map(|(id, _)| id.clone())),
        model: settings.last_model.clone(),
        folders: settings.folders.clone(),
    }
}

pub struct Tip(pub &'static str);

impl Render for Tip {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        Tip::bubble(self.0.into(), cx)
    }
}

impl Tip {
    fn bubble(text: SharedString, cx: &App) -> gpui::Div {
        let theme = *cx.theme();
        div()
            .px_2()
            .py_1()
            .rounded(px(6.))
            .bg(theme.elevated)
            .border_1()
            .border_color(theme.border_strong)
            .shadow_md()
            .text_size(px(12.))
            .text_color(theme.text)
            .font_family(crate::theme::UI_FONT)
            .child(text)
    }
}

impl Focusable for Workspace {
    fn focus_handle(&self, _: &App) -> FocusHandle {
        self.focus_handle.clone()
    }
}

impl Render for Workspace {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let attention = self.store.read(cx).attention_count_at(self.current_key().as_ref());
        let title = if attention > 0 { format!("ent ({attention})") } else { "ent".to_string() };
        window.set_window_title(&title);
        self.notify_changes(window, cx);
        let root = div()
            .key_context("Workspace")
            .track_focus(&self.focus_handle)
            .size_full()
            .relative()
            .flex()
            .flex_col()
            .bg(theme.app)
            .text_color(theme.text)
            .font_family(crate::theme::UI_FONT)
            .text_size(px(13.))
            .capture_key_up(|event, _, _| {
                if event.keystroke.key == "enter" {
                    crate::input::enter_released();
                }
            })
            .on_action(cx.listener(|_, _: &Quit, _, cx| cx.quit()));
        if let Some(signin) = self.signin.clone() {
            return root.child(signin).into_any_element();
        }
        if self.authenticating && !self.store.read(cx).has_cached_data() {
            return root
                .child(div().size_full().flex().items_center().justify_center().text_color(theme.faint).child("Opening ent…"))
                .into_any_element();
        }
        let sidebar_hidden = self.settings.sidebar_hidden;
        let main = self.render_main(window, cx);
        let toast = self.render_toast(cx);
        let sidebar = (!sidebar_hidden).then(|| self.render_sidebar(window, cx));
        let quick_switch = self.render_quick_switch(window, cx);
        let modal = self.modal.as_ref().map(|modal| match modal {
            Modal::Palette(p) => p.clone().into_any_element(),
            Modal::Dialog(d) => d.clone().into_any_element(),
            Modal::NewSandbox(d) => d.clone().into_any_element(),
            Modal::View(v) => v.clone().into_any_element(),
        });
        root.on_action(cx.listener(|this, _: &OpenPalette, window, cx| this.open_palette(false, window, cx)))
            .on_action(cx.listener(|this, _: &OpenPreview, window, cx| this.open_palette(true, window, cx)))
            .on_action(cx.listener(|this, _: &NewSession, window, cx| this.open_new_session(window, cx)))
            .on_action(cx.listener(|this, _: &NewSandbox, window, cx| this.open_new_sandbox(window, cx)))
            .on_action(cx.listener(|this, _: &GoHome, window, cx| this.navigate(Route::Home, window, cx)))
            .on_action(cx.listener(|this, _: &GoRoutines, window, cx| this.navigate(Route::Routines, window, cx)))
            .on_action(cx.listener(|this, _: &GoSettings, window, cx| this.navigate(Route::Settings, window, cx)))
            .on_action(cx.listener(|this, _: &ToggleTheme, window, cx| this.toggle_theme(window, cx)))
            .on_action(cx.listener(|this, _: &ToggleSidebar, window, cx| this.run(Command::ToggleSidebar, window, cx)))
            .on_action(cx.listener(|this, _: &Refresh, window, cx| this.run(Command::Refresh, window, cx)))
            .on_action(cx.listener(|this, _: &NextSession, window, cx| this.step_session(1, window, cx)))
            .on_action(cx.listener(|this, _: &PreviousSession, window, cx| this.step_session(-1, window, cx)))
            .on_action(cx.listener(|this, _: &NextAttention, window, cx| this.next_attention(window, cx)))
            .on_action(cx.listener(|this, _: &SwitchNext, window, cx| this.switch_step(1, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchPrevious, window, cx| this.switch_step(-1, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchSearch, window, cx| this.switch_search(window, cx)))
            .on_action(cx.listener(|this, _: &SwitchOpen, window, cx| this.finish_quick_switch(true, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchCancel, window, cx| this.finish_quick_switch(false, window, cx)))
            .on_action(cx.listener(|this, _: &Recent1, window, cx| this.jump_recent(0, window, cx)))
            .on_action(cx.listener(|this, _: &Recent2, window, cx| this.jump_recent(1, window, cx)))
            .on_action(cx.listener(|this, _: &Recent3, window, cx| this.jump_recent(2, window, cx)))
            .on_action(cx.listener(|this, _: &Recent4, window, cx| this.jump_recent(3, window, cx)))
            .on_action(cx.listener(|this, _: &Recent5, window, cx| this.jump_recent(4, window, cx)))
            .on_action(cx.listener(|this, _: &Recent6, window, cx| this.jump_recent(5, window, cx)))
            .on_action(cx.listener(|this, _: &Recent7, window, cx| this.jump_recent(6, window, cx)))
            .on_action(cx.listener(|this, _: &Recent8, window, cx| this.jump_recent(7, window, cx)))
            .on_action(cx.listener(|this, _: &Recent9, window, cx| this.jump_recent(8, window, cx)))
            .on_key_down(cx.listener(|this, event: &gpui::KeyDownEvent, window, cx| {
                let keys = &event.keystroke;
                let plain = !keys.modifiers.control && !keys.modifiers.alt && !keys.modifiers.platform;
                if keys.key == "/" && plain && this.focus_handle.is_focused(window) && this.modal.is_none() {
                    match this.route {
                        Route::Home => this.focus_sessions_search(window, cx),
                        Route::Session(..) => match this.current_view(cx) {
                            Some(view) => focus_composer(&view, window, cx),
                            None => return,
                        },
                        _ => return,
                    }
                    cx.stop_propagation();
                }
            }))
            .on_action(cx.listener(|this, _: &SwitchTo1, window, cx| this.switch_to(0, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo2, window, cx| this.switch_to(1, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo3, window, cx| this.switch_to(2, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo4, window, cx| this.switch_to(3, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo5, window, cx| this.switch_to(4, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo6, window, cx| this.switch_to(5, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo7, window, cx| this.switch_to(6, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo8, window, cx| this.switch_to(7, window, cx)))
            .on_action(cx.listener(|this, _: &SwitchTo9, window, cx| this.switch_to(8, window, cx)))
            .on_modifiers_changed(cx.listener(|this, event: &gpui::ModifiersChangedEvent, window, cx| {
                if this.quick_switch.is_some() && !event.modifiers.alt {
                    this.finish_quick_switch(true, window, cx);
                }
            }))
            .on_action(cx.listener(|this, _: &OpenTerminal, _, cx| {
                let id = this.current_sandbox_id(cx);
                this.open_terminal(id, cx)
            }))
            .on_action(cx.listener(|this, _: &SignOut, window, cx| this.sign_out(window, cx)))
            .on_action(cx.listener(|this, _: &Dismiss, window, cx| {
                if this.modal_saving(cx) {
                    return;
                }
                if this.modal.is_some() {
                    this.close_modal(window, cx);
                } else {
                    this.store.update(cx, |store, cx| store.dismiss_toast(cx));
                }
            }))
            .child(
                div()
                    .flex_1()
                    .min_h_0()
                    .flex()
                    .children(sidebar)
                    .child(div().flex_1().min_w_0().h_full().child(main)),
            )
            .when_some(toast, |d, toast| d.child(toast))
            .when_some(quick_switch, |d, quick_switch| d.child(quick_switch))
            .when_some(modal, |d, modal| {
                d.child(
                    div()
                        .id("modal-overlay")
                        .absolute()
                        .inset_0()
                        .occlude()
                        .bg(theme.overlay)
                        .flex()
                        .flex_col()
                        .items_center()
                        .pt(px(96.))
                        .on_mouse_down(MouseButton::Left, cx.listener(|this, _, window, cx| this.close_modal(window, cx)))
                        .child(div().on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation()).child(modal)),
                )
            })
            .into_any_element()
    }
}
