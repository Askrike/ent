use std::collections::HashSet;
use std::ops::Range;

use gpui::{
    AnyElement, App, AppContext as _, Context, Entity, FocusHandle, Focusable, FontWeight,
    MouseButton, SharedString, Subscription, UniformListScrollHandle, Window, actions, div, prelude::*,
    px, uniform_list,
};

use crate::api::{self, Client};
use crate::dialogs::{Choice, Dialog, DialogEvent, ModelPick};
use crate::palette::{Command, Palette, PaletteEvent, PaletteItem};
use crate::settings::{Settings, ThemeChoice, TokenOrigin};
use crate::signin::{SignIn, SignInEvent};
use crate::store::{Link, SessionRequest, SessionTarget, Store, StoreEvent, UpdateState, sessions_of};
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
    View(gpui::AnyView),
}

#[derive(Clone, PartialEq)]
enum Row {
    Label(&'static str),
    Attention(String, String),
    Recent(String, String),
    Login(String),
    Sandbox(String),
    Session(String, String),
    More(String, usize),
    Empty(&'static str),
}

const ROW_HEIGHT: f32 = 30.;
pub const TOOLBAR_HEIGHT: f32 = 52.;
const SIDEBAR_WIDTH: f32 = 260.;
const SESSIONS_SHOWN: usize = 6;
const RECENT_SHOWN: usize = 8;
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
    rows_revision: Option<(u64, usize)>,
    show_all: HashSet<String>,
    sidebar_scroll: UniformListScrollHandle,
    focus_handle: FocusHandle,
    authenticating: bool,
    origin: TokenOrigin,
    pub home_composer: Entity<crate::input::TextInput>,
    pub home_sandbox: Option<String>,
    pub desktop: Option<Entity<crate::desktop_view::DesktopView>>,
    pub ext_page: Option<crate::ext_page::ExtPage>,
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
                this.notify_changes(window, cx);
                this.remember_login(cx);
                cx.notify();
            }),
            cx.subscribe_in(&store, window, Self::on_store_event),
            cx.observe_window_activation(window, |this, window, cx| {
                if !window.is_window_active() {
                    this.finish_quick_switch(false, window, cx);
                }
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
        let home_composer = cx.new(|cx| crate::input::TextInput::new(cx, "Describe a task for Claude…").multiline(10));
        subscriptions.push(cx.subscribe_in(&home_composer, window, |this: &mut Self, _, event: &crate::input::InputEvent, window, cx| match event {
            crate::input::InputEvent::Submit => this.start_from_home(window, cx),
            crate::input::InputEvent::Changed => cx.notify(),
            _ => {}
        }));
        let mut workspace = Self {
            home_composer,
            home_sandbox: None,
            desktop: None,
            ext_page: None,
            stats_task: None,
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
            rows_revision: None,
            show_all: HashSet::new(),
            sidebar_scroll: UniformListScrollHandle::new(),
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
        self.home_sandbox = None;
        self.modal = None;
        self.show_all.clear();
        self.rows_revision = None;
        self.marks = None;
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
                self.open_session(session.sandbox_id.clone(), session.id.clone(), window, cx);
            }
            StoreEvent::SessionFailed(prompt) => {
                if self.home_composer.read(cx).text().trim().is_empty() {
                    let prompt = prompt.clone();
                    self.home_composer.update(cx, |c, cx| c.set_text(prompt, cx));
                }
            }
            StoreEvent::ShowDesktop(sandbox_id) => self.navigate(Route::Desktop(sandbox_id.clone()), window, cx),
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
        let hidden = sessions_of(&self.store.read(cx).sessions, &sandbox_id).iter().position(|s| s.id == session_id).is_some_and(|i| i >= SESSIONS_SHOWN);
        if hidden && self.show_all.insert(sandbox_id.clone()) {
            self.rows_revision = None;
        }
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
                }
                self.route = other;
                self.start_stats_polling(cx);
                self.focus_handle.focus(window, cx);
                self.reveal_selection(cx);
                cx.notify();
            }
        }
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
                        Route::Sandboxes => this.store.read(cx).sandboxes.iter().filter(|s| s.running()).map(|s| s.id.clone()).collect(),
                        _ => return false,
                    };
                    let running: Vec<String> = ids.into_iter().filter(|id| this.store.read(cx).sandbox(id).is_some_and(|s| s.running())).collect();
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

    fn rebuild_rows(&mut self, cx: &App) {
        let store = self.store.read(cx);
        let key = (store.revision, self.show_all.len() + self.settings.collapsed.len() * 1000);
        if self.rows_revision == Some(key) {
            return;
        }
        self.rows_revision = Some(key);
        let mut rows = Vec::new();
        let attention = store.needs_you();
        let orphan_logins: Vec<_> = store
            .logins
            .iter()
            .filter(|l| !attention.iter().any(|s| s.sandbox_id == l.sandbox_id && s.id == l.claude_id))
            .collect();
        if !attention.is_empty() || !orphan_logins.is_empty() {
            rows.push(Row::Label("Needs you"));
            for session in &attention {
                rows.push(Row::Attention(session.sandbox_id.clone(), session.id.clone()));
            }
            for login in orphan_logins {
                rows.push(Row::Login(login.id.clone()));
            }
        }
        let recent = store.recent_sessions();
        if !recent.is_empty() {
            rows.push(Row::Label("Recent"));
            for session in recent.iter().take(RECENT_SHOWN) {
                rows.push(Row::Recent(session.sandbox_id.clone(), session.id.clone()));
            }
        }
        if store.sandboxes.is_empty() {
            rows.push(Row::Empty(if store.loaded { "No sandboxes yet" } else { "Loading…" }));
        }
        let mut sandboxes: Vec<_> = store.sandboxes.iter().collect();
        sandboxes.sort_by_key(|s| (!s.running(), s.name.clone()));
        for sandbox in sandboxes {
            rows.push(Row::Sandbox(sandbox.id.clone()));
            if self.settings.collapsed.contains(&sandbox.id) || !sandbox.running() {
                continue;
            }
            let sessions = sessions_of(&store.sessions, &sandbox.id);
            let limit = if self.show_all.contains(&sandbox.id) { usize::MAX } else { SESSIONS_SHOWN };
            for session in sessions.iter().take(limit) {
                rows.push(Row::Session(sandbox.id.clone(), session.id.clone()));
            }
            if sessions.len() > limit {
                rows.push(Row::More(sandbox.id.clone(), sessions.len() - limit));
            }
        }
        self.rows = rows;
    }

    fn row_route(row: &Row) -> Option<Route> {
        match row {
            Row::Attention(a, b) | Row::Recent(a, b) | Row::Session(a, b) => Some(Route::Session(a.clone(), b.clone())),
            Row::Sandbox(id) => Some(Route::Sandbox(id.clone())),
            _ => None,
        }
    }

    fn reveal_selection(&mut self, cx: &App) {
        self.rebuild_rows(cx);
        let route = self.route.clone();
        if let Some(index) = self.rows.iter().position(|r| Self::row_route(r).as_ref() == Some(&route)) {
            self.sidebar_scroll.scroll_to_item(index, gpui::ScrollStrategy::Nearest);
        }
    }

    fn step_session(&mut self, delta: isize, window: &mut Window, cx: &mut Context<Self>) {
        self.rebuild_rows(cx);
        let targets: Vec<Route> = self.rows.iter().filter(|row| !matches!(row, Row::Recent(..))).filter_map(Self::row_route).collect();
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
            let indicator = if store.session_needs_you(session) {
                Some(theme.warning)
            } else if session.working || session.starting {
                Some(theme.link)
            } else {
                None
            };
            let meta: SharedString = if session.cwd.is_empty() {
                session.sandbox_name.clone().into()
            } else {
                format!("{} · {}", session.sandbox_name, ui::short_path(&session.cwd)).into()
            };
            let title: SharedString = session.display_title().to_string().into();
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
                    .child(div().w(px(8.)).flex_none().flex().justify_center().children(indicator.map(ui::dot)))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().truncate().text_size(px(13.5)).text_color(theme.text).when(session.unread, |d| d.font_weight(FontWeight::MEDIUM)).child(title))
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
        let list: Vec<(String, String)> = store.needs_you().iter().map(|s| (s.sandbox_id.clone(), s.id.clone())).collect();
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
        let items = self.palette_items(previews_only, cx);
        let placeholder = if previews_only { "Open a preview…" } else { "Search sessions, sandboxes and commands…" };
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
                items.push(item("Needs you", session.display_title().to_string(), session.sandbox_name.clone(), None, Command::OpenSession(session.sandbox_id.clone(), session.id.clone())));
            }
            let current = self.current_sandbox_id(cx);
            items.push(item("Command", "New Claude session".into(), String::new(), Some("secondary-n"), Command::NewSession));
            items.push(item("Command", "New sandbox".into(), String::new(), Some("secondary-shift-n"), Command::NewSandbox));
            items.push(item("Command", "Go home".into(), String::new(), Some("secondary-shift-h"), Command::Home));
            items.push(item("Command", "Routines and reminders".into(), String::new(), Some("secondary-shift-r"), Command::Routines));
            items.push(item("Command", "All sandboxes".into(), String::new(), None, Command::Sandboxes));
            items.push(item("Command", "Templates".into(), String::new(), None, Command::Templates));
            items.push(item("Command", "Settings".into(), String::new(), Some("secondary-,"), Command::Settings));
            for page_ref in &store.ext_pages {
                items.push(item("Command", page_ref.title.clone(), "in Settings".into(), None, Command::OpenPage(page_ref.clone())));
            }
            items.push(item("Command", "Jump to what needs you".into(), String::new(), Some("secondary-j"), Command::NextAttention));
            if let Route::Session(sandbox_id, session_id) = &self.route {
                if store.session(sandbox_id, session_id).is_some_and(|s| !s.archived) {
                    items.push(item("Session", "Archive this session".into(), "stops Claude and hides it; a new message brings it back".into(), None, Command::ArchiveSession(sandbox_id.clone(), session_id.clone())));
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
        for session in store.sessions.iter().filter(|s| !s.archived) {
            items.push(item("Session", session.display_title().to_string(), format!("{} · {}", session.sandbox_name, crate::time::ago(&session.updated_at)), None, Command::OpenSession(session.sandbox_id.clone(), session.id.clone())));
        }
        for session in store.sessions.iter().filter(|s| s.archived) {
            items.push(item("Archived", format!("Restore {}", session.display_title()), format!("{} · {}", session.sandbox_name, crate::time::ago(&session.updated_at)), None, Command::RestoreSession(session.sandbox_id.clone(), session.id.clone())));
        }
        for template in store.templates.iter().filter(|t| t.state == "ready") {
            items.push(item("Template", format!("New sandbox from {}", template.name), format!("v{}", template.version), None, Command::NewFromTemplate(template.name.clone())));
        }
        for routine in &store.routines {
            items.push(item("Routine", format!("Run {}", routine.display_name()), routine.describe.clone(), None, Command::RunRoutine(routine.id.clone())));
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
                DialogEvent::NewSession { target, prompt, model, subagent_model } => {
                    this.remember_models(model, subagent_model);
                    let request = SessionRequest { target: SessionTarget::parse(target), prompt: prompt.clone(), model: model.clone(), subagent_model: subagent_model.clone() };
                    this.store.update(cx, |store, cx| store.start_session(request, cx));
                }
                DialogEvent::NewSandbox { name, size } => {
                    let (name, size) = (name.clone(), size.clone());
                    let workspace = cx.entity().downgrade();
                    let retry_workspace = workspace.clone();
                    let window_handle = window.window_handle();
                    let (retry_name, retry_size) = (name.clone(), size.clone());
                    this.store.update(cx, |store, cx| {
                        store.create_sandbox(
                            name,
                            size,
                            cx,
                            move |store, sandbox, cx| {
                                store.toast(format!("Creating {}", sandbox.name), Some("It starts in a few seconds.".into()), false, cx);
                                let id = sandbox.id.clone();
                                workspace
                                    .update(cx, |this, cx| {
                                        this.route = Route::Sandbox(id);
                                        cx.notify();
                                    })
                                    .ok();
                            },
                            move |_, error, cx| {
                                cx.defer(move |cx| {
                                    window_handle
                                        .update(cx, |_, window, cx| {
                                            retry_workspace
                                                .update(cx, |this, cx| this.reopen_new_sandbox(&retry_name, &retry_size, &error, window, cx))
                                                .ok();
                                        })
                                        .ok();
                                });
                            },
                        )
                    });
                }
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
                DialogEvent::EnvVar { key, value } => {
                    let (key, value) = (key.clone(), value.clone());
                    this.store.update(cx, |store, cx| store.set_env(key, value, cx));
                }
                DialogEvent::Confirmed => {
                    this.close_modal(window, cx);
                    this.confirm_ext_action(window, cx);
                    return;
                }
                DialogEvent::Dismiss => {}
            }
            this.close_modal(window, cx);
        }));
        self.modal = Some(Modal::Dialog(dialog));
        cx.notify();
    }

    pub fn home_sandbox_choice(&self, cx: &App) -> Option<(String, String)> {
        let store = self.store.read(cx);
        let targets = crate::store::session_targets(&store.sandboxes);
        let find = |id: &str| targets.iter().find(|(t, _)| t.sandbox_id() == Some(id));
        self.home_sandbox
            .as_deref()
            .and_then(find)
            .or_else(|| self.settings.last_session.as_ref().and_then(|(id, _)| find(id)).filter(|(t, _)| matches!(t, SessionTarget::Running(_))))
            .or(targets.first())
            .map(|(t, label)| (t.key(), label.clone()))
    }

    pub fn cycle_home_sandbox(&mut self, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        let targets = crate::store::session_targets(&store.sandboxes);
        if targets.is_empty() {
            return;
        }
        let current = self.home_sandbox_choice(cx).map(|(key, _)| key);
        let index = current.and_then(|key| targets.iter().position(|(t, _)| t.key() == key)).map(|i| (i + 1) % targets.len()).unwrap_or(0);
        self.home_sandbox = targets[index].0.sandbox_id().map(str::to_string);
        cx.notify();
    }

    pub fn model_pick(&self, cx: &App) -> ModelPick {
        let defaults = self.store.read(cx).integrations.as_ref().map(|i| i.session_model.clone()).unwrap_or_default();
        let models = crate::models::model_values(&defaults.model);
        let subagents = crate::models::subagent_values();
        let wanted_model = self.settings.last_model.clone().map(|m| crate::models::choice(&m)).unwrap_or_else(|| crate::models::choice(&defaults.model));
        let wanted_subagent = self.settings.last_subagent_model.clone().unwrap_or_else(|| crate::models::choice(&defaults.subagent_model));
        let model = models.iter().position(|m| m.0 == wanted_model).or_else(|| models.iter().position(|m| m.0 == crate::models::choice(&defaults.model))).unwrap_or(0);
        let subagent = subagents.iter().position(|m| m.0 == wanted_subagent).unwrap_or(0);
        ModelPick { models, model, subagents, subagent }
    }

    fn remember_models(&mut self, model: &str, subagent_model: &str) {
        self.settings.last_model = Some(model.to_string());
        self.settings.last_subagent_model = Some(subagent_model.to_string());
        self.settings.save();
    }

    pub fn cycle_home_model(&mut self, subagents: bool, cx: &mut Context<Self>) {
        let pick = self.model_pick(cx);
        let (model, subagent) = if subagents {
            (pick.models[pick.model].0.clone(), pick.subagents[(pick.subagent + 1) % pick.subagents.len()].0.clone())
        } else {
            (pick.models[(pick.model + 1) % pick.models.len()].0.clone(), pick.subagents[pick.subagent].0.clone())
        };
        self.remember_models(&model, &subagent);
        cx.notify();
    }

    pub fn start_from_home(&mut self, _: &mut Window, cx: &mut Context<Self>) {
        let prompt = self.home_composer.read(cx).text().trim().to_string();
        if prompt.is_empty() {
            return;
        }
        let Some((key, _)) = self.home_sandbox_choice(cx) else {
            self.store.update(cx, |store, cx| store.toast("None of your sandboxes can take a session right now", Some("Open Sandboxes to see why.".into()), true, cx));
            return;
        };
        let pick = self.model_pick(cx);
        let request = SessionRequest {
            target: SessionTarget::parse(&key),
            prompt,
            model: pick.models[pick.model].0.clone(),
            subagent_model: pick.subagents[pick.subagent].0.clone(),
        };
        self.home_composer.update(cx, |c, cx| c.set_text("", cx));
        self.store.update(cx, |store, cx| store.start_session(request, cx));
    }

    fn open_new_session(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        let first_price = crate::store::first_sandbox_price(&store.sizes);
        let choices: Vec<Choice> = crate::store::session_targets(&store.sandboxes)
            .into_iter()
            .map(|(target, label)| {
                let detail = match (&target, &first_price) {
                    (SessionTarget::Stopped(_), _) => "Starts when you send".to_string(),
                    (SessionTarget::New, Some(price)) => format!("{price} · created when you send"),
                    (SessionTarget::New, None) => "Created when you send".to_string(),
                    _ => String::new(),
                };
                Choice { id: target.key(), label: label.into(), detail: detail.into() }
            })
            .collect();
        let preferred = self.current_sandbox_id(cx);
        let selected = preferred.and_then(|id| choices.iter().position(|c| SessionTarget::parse(&c.id).sandbox_id() == Some(id.as_str()))).unwrap_or(0);
        let pick = self.model_pick(cx);
        let dialog = cx.new(|cx| Dialog::new_session(choices, selected, pick, window, cx));
        self.open_dialog(dialog, window, cx);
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
        let needs: HashSet<(String, String)> = store.needs_you().iter().map(|s| (s.sandbox_id.clone(), s.id.clone())).collect();
        let mut marks = std::collections::HashMap::new();
        let mut alerts = Vec::new();
        for session in store.sessions.iter().filter(|s| !s.archived) {
            let key = (session.sandbox_id.clone(), session.id.clone());
            let mark = crate::notify::SessionMark { needs_you: needs.contains(&key), working: session.working || session.starting };
            if let Some(before) = self.marks.as_ref().and_then(|(_, old)| old.get(&key)) {
                if let Some(alert) = crate::notify::alert_for(*before, mark) {
                    let title = if session.title.is_empty() { session.sandbox_name.clone() } else { session.title.clone() };
                    alerts.push((alert, title, session.sandbox_name.clone()));
                }
            }
            marks.insert(key, mark);
        }
        let first = self.marks.is_none();
        self.marks = Some((revision, marks));
        if first || self.settings.quiet || window.is_window_active() {
            return;
        }
        for (alert, title, sandbox) in alerts.into_iter().take(3) {
            match alert {
                crate::notify::Alert::NeedsYou => crate::notify::send("Claude needs you", &format!("{title} · {sandbox}")),
                crate::notify::Alert::Finished => crate::notify::send("Claude finished", &format!("{title} · {sandbox}")),
            }
        }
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

    fn reopen_new_sandbox(&mut self, name: &str, size: &str, error: &crate::api::ApiError, window: &mut Window, cx: &mut Context<Self>) {
        if self.modal.is_some() {
            self.store.update(cx, |store, cx| store.toast("Could not create the sandbox", Some(error.message.clone()), true, cx));
            return;
        }
        let sizes = self.store.read(cx).sizes.clone();
        let dialog = cx.new(|cx| Dialog::retry_new_sandbox(&sizes, name, size, error, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn open_new_sandbox(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let sizes = self.store.read(cx).sizes.clone();
        let dialog = cx.new(|cx| Dialog::new_sandbox(&sizes, window, cx));
        self.open_dialog(dialog, window, cx);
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

    fn close_modal(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.modal.take().is_some() {
            match self.current_view(cx) {
                Some(view) => focus_composer(&view, window, cx),
                None => self.focus_handle.focus(window, cx),
            }
            cx.notify();
        }
    }

    fn render_sidebar_rows(&mut self, range: Range<usize>, _: &mut Window, cx: &mut Context<Self>) -> Vec<AnyElement> {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let mut out = Vec::with_capacity(range.len());
        for index in range {
            let Some(row) = self.rows.get(index).cloned() else { continue };
            let selected = Self::row_route(&row).as_ref() == Some(&self.route);
            let base = div()
                .id(("row", index))
                .h(px(ROW_HEIGHT))
                .w_full()
                .min_w_0()
                .px_2()
                .flex()
                .items_center()
                .gap_2()
                .rounded(px(6.))
                .text_size(px(13.))
                .text_color(theme.muted)
                .when(selected, |d| d.bg(theme.selected).text_color(theme.text))
                .when(!selected, |d| d.hover(|s| s.bg(theme.hover)));
            let element = match &row {
                Row::Label(label) => div()
                    .h(px(ROW_HEIGHT))
                    .px_2()
                    .pt_3()
                    .flex()
                    .items_center()
                    .child(ui::section_label(*label, cx))
                    .into_any_element(),
                Row::Empty(text) => div().h(px(ROW_HEIGHT)).px_2().flex().items_center().text_size(px(12.5)).text_color(theme.faint).child(*text).into_any_element(),
                Row::Attention(sandbox_id, session_id) | Row::Recent(sandbox_id, session_id) | Row::Session(sandbox_id, session_id) => {
                    let Some(session) = store.session(sandbox_id, session_id) else {
                        out.push(div().h(px(ROW_HEIGHT)).into_any_element());
                        continue;
                    };
                    let attention = matches!(row, Row::Attention(..) | Row::Recent(..));
                    let indicator: Option<AnyElement> = if store.session_needs_you(session) {
                        Some(ui::dot(theme.warning).into_any_element())
                    } else if session.working || session.starting {
                        Some(ui::dot(theme.link).into_any_element())
                    } else {
                        None
                    };
                    let unread = session.unread && !selected;
                    let title: SharedString = session.display_title().to_string().into();
                    let meta: SharedString = if attention { session.sandbox_name.clone().into() } else { crate::time::ago(&session.updated_at).into() };
                    let route = Route::Session(sandbox_id.clone(), session_id.clone());
                    base.cursor_pointer()
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .when(unread, |d| d.text_color(theme.text).font_weight(FontWeight::MEDIUM))
                        .child(div().flex_1().min_w_0().truncate().child(title))
                        .children(indicator)
                        .child(div().flex_none().text_size(px(11.5)).font_weight(FontWeight::NORMAL).text_color(theme.faint).child(meta))
                        .into_any_element()
                }
                Row::Login(id) => {
                    let Some(login) = store.logins.iter().find(|l| &l.id == id).cloned() else {
                        out.push(div().h(px(ROW_HEIGHT)).into_any_element());
                        continue;
                    };
                    let route = Route::Sandbox(login.sandbox_id.clone());
                    base.cursor_pointer()
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(div().flex_1().min_w_0().truncate().child(format!("Sign in to {}", login.site)))
                        .child(ui::dot(theme.warning))
                        .child(div().flex_none().text_size(px(11.5)).text_color(theme.faint).child(login.sandbox_name.clone()))
                        .into_any_element()
                }
                Row::Sandbox(id) => {
                    let Some(sandbox) = store.sandbox(id) else {
                        out.push(div().h(px(ROW_HEIGHT)).into_any_element());
                        continue;
                    };
                    let collapsed = self.settings.collapsed.contains(id);
                    let running = sandbox.running();
                    let busy = sandbox.busy() || store.busy.contains(id);
                    let toggle_id = id.clone();
                    let route = Route::Sandbox(id.clone());
                    let state: SharedString = if busy {
                        format!("{}…", sandbox.state).into()
                    } else if running {
                        SharedString::default()
                    } else {
                        sandbox.state.clone().into()
                    };
                    let group: SharedString = format!("sandbox-{index}").into();
                    div()
                        .id(("sandbox-row", index))
                        .group(group.clone())
                        .h(px(ROW_HEIGHT))
                        .mt_2()
                        .w_full()
                        .px_2()
                        .flex()
                        .items_center()
                        .gap_1p5()
                        .rounded(px(6.))
                        .cursor_pointer()
                        .text_size(px(11.5))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(if selected { theme.text } else { theme.faint })
                        .when(selected, |d| d.bg(theme.selected))
                        .when(!selected, |d| d.hover(|s| s.bg(theme.hover).text_color(theme.muted)))
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(div().flex_1().min_w_0().truncate().child(sandbox.name.clone()))
                        .when(sandbox.state == "error", |d| d.child(ui::dot(theme.danger)))
                        .when(!state.is_empty(), |d| d.child(div().flex_none().font_weight(FontWeight::NORMAL).child(state)))
                        .when(running, |d| {
                            d.child(
                                div()
                                    .id(("toggle", index))
                                    .flex_none()
                                    .size(px(18.))
                                    .rounded(px(4.))
                                    .flex()
                                    .items_center()
                                    .justify_center()
                                    .invisible()
                                    .group_hover(group, |s| s.visible())
                                    .hover(|s| s.bg(theme.hover))
                                    .child(ui::icon(if collapsed { Icon::ChevronRight } else { Icon::ChevronDown }, 12., theme.faint))
                                    .on_click(cx.listener(move |this, _, _, cx| {
                                        cx.stop_propagation();
                                        if let Some(i) = this.settings.collapsed.iter().position(|c| c == &toggle_id) {
                                            this.settings.collapsed.remove(i);
                                        } else {
                                            this.settings.collapsed.push(toggle_id.clone());
                                        }
                                        this.settings.save();
                                        this.rows_revision = None;
                                        cx.notify();
                                    })),
                            )
                        })
                        .into_any_element()
                }
                Row::More(id, hidden) => {
                    let id = id.clone();
                    base.cursor_pointer()
                        .text_size(px(12.))
                        .text_color(theme.faint)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.show_all.insert(id.clone());
                            this.rows_revision = None;
                            cx.notify();
                        }))
                        .child(format!("View all ({})", hidden + SESSIONS_SHOWN))
                        .into_any_element()
                }
            };
            out.push(div().w(px(SIDEBAR_WIDTH)).px_2p5().child(element).into_any_element());
        }
        out
    }

    fn render_sidebar(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        self.rebuild_rows(cx);
        let store = self.store.read(cx);
        let routines_selected = matches!(self.route, Route::Routines | Route::Routine(_));
        let home_selected = self.route == Route::Home;
        let attention = store.attention_count();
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
        let update = store.update.clone();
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
                    .px_2p5()
                    .pt(px(if crate::theme::MAC { 0. } else { 10. }))
                    .pb_1()
                    .flex()
                    .flex_col()
                    .gap_px()
                    .child(nav_row("nav-home", Icon::Overview, "Home", home_selected, if attention > 0 { Some(attention.to_string()) } else { None }, None, &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Home, window, cx))))
                    .child(nav_row("nav-new", Icon::Plus, "New session", false, None, Some("secondary-n"), &theme).on_click(cx.listener(|this, _, window, cx| this.open_new_session(window, cx))))
                    .child(nav_row("nav-search", Icon::Search, "Search", false, None, Some("secondary-k"), &theme).on_click(cx.listener(|this, _, window, cx| this.open_palette(false, window, cx))))
                    .child(nav_row("nav-sandboxes", Icon::Sandbox, "Sandboxes", self.route == Route::Sandboxes, None, None, &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Sandboxes, window, cx))))
                    .child(nav_row("nav-templates", Icon::Template, "Templates", self.route == Route::Templates, None, None, &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Templates, window, cx))))
                    .child(nav_row("nav-routines", Icon::Repeat, "Routines", routines_selected, None, None, &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Routines, window, cx)))),
            )
            .child(div().mx_4().my_1().h(px(1.)).bg(theme.border))
            .child(
                div().flex_1().min_h_0().overflow_hidden().child(
                    uniform_list("sidebar", self.rows.len(), cx.processor(|this, range, window, cx| this.render_sidebar_rows(range, window, cx)))
                        .track_scroll(&self.sidebar_scroll)
                        .size_full()
                        .pb_2(),
                ),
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
                    .id("sidebar-footer")
                    .flex_none()
                    .h(px(36.))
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
                            .id("sidebar-server")
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_color(theme.faint)
                            .cursor_pointer()
                            .hover(|s| s.text_color(theme.muted))
                            .tooltip(|_, cx| cx.new(|_| Tip("Switch server")).into())
                            .on_click(cx.listener(|this, _, window, cx| this.open_server_switcher(window, cx)))
                            .child(link_detail.unwrap_or(host)),
                    )
                    .child(
                        ui::icon_button("sidebar-settings", Icon::Settings, &theme)
                            .tooltip(|_, cx| cx.new(|_| Tip("Settings")).into())
                            .on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Settings, window, cx))),
                    ),
            )
            .into_any_element()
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
                                    d.child(div().pt_1p5().child(ui::button("toast-link", link.label).small().on_click(cx.listener(move |this, _, window, cx| this.open_server_link(&href, window, cx)))))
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
                    self.render_home(window, cx).into_any_element()
                }
            },
            Route::Home => self.render_home(window, cx).into_any_element(),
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

fn nav_row(id: &'static str, which: Icon, label: &'static str, selected: bool, badge: Option<String>, keys: Option<&'static str>, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let group: SharedString = format!("{id}-group").into();
    div()
        .id(id)
        .group(group.clone())
        .h(px(ROW_HEIGHT))
        .px_2()
        .flex()
        .items_center()
        .gap_2p5()
        .rounded(px(6.))
        .text_size(px(13.))
        .cursor_pointer()
        .text_color(if selected { theme.text } else { theme.muted })
        .when(selected, |d| d.bg(theme.selected))
        .when(!selected, |d| d.hover(|s| s.bg(theme.hover).text_color(theme.text)))
        .child(ui::icon(which, 15., if selected { theme.text } else { theme.muted }))
        .child(div().flex_1().child(label))
        .when_some(badge, |d, badge| d.child(ui::chip(badge, theme.warning)))
        .when_some(keys, |d, keys| {
            d.child(div().invisible().group_hover(group, |s| s.visible()).text_size(px(11.5)).text_color(theme.faint).child(ui::shortcut_label(keys)))
        })
}

pub struct Tip(pub &'static str);

impl Render for Tip {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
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
            .child(self.0)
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
        let attention = self.store.read(cx).attention_count();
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
        let sidebar = (!sidebar_hidden).then(|| self.render_sidebar(cx));
        let quick_switch = self.render_quick_switch(window, cx);
        let modal = self.modal.as_ref().map(|modal| match modal {
            Modal::Palette(p) => p.clone().into_any_element(),
            Modal::Dialog(d) => d.clone().into_any_element(),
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
