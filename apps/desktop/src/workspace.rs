use std::collections::HashSet;
use std::ops::Range;

use gpui::{
    AnyElement, App, AppContext as _, Context, Entity, FocusHandle, Focusable, FontWeight,
    MouseButton, SharedString, Subscription, UniformListScrollHandle, Window, actions, div, prelude::*,
    px, uniform_list,
};

use crate::api::{self, Client};
use crate::dialogs::{Choice, Dialog, DialogEvent};
use crate::palette::{Command, Palette, PaletteEvent, PaletteItem};
use crate::settings::{Settings, ThemeChoice, TokenOrigin};
use crate::signin::{SignIn, SignInEvent};
use crate::store::{Link, Store, StoreEvent, sessions_of};
use crate::theme::{ActiveTheme, Theme};
use crate::transcript::SessionView;
use crate::ui::{self, button};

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
        Dismiss,
        Quit,
        SignOut,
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
        crate::ui::bind("escape", Dismiss, ctx),
        crate::ui::bind("secondary-q", Quit, None),
    ]);
}

#[derive(Clone, PartialEq)]
pub enum Route {
    Home,
    Sandbox(String),
    Session(String, String),
    Routines,
}

enum Modal {
    Palette(Entity<Palette>),
    Dialog(Entity<Dialog>),
}

#[derive(Clone, PartialEq)]
enum Row {
    Label(&'static str),
    Attention(String, String),
    Login(String),
    Sandbox(String),
    Session(String, String),
    More(String, usize),
    Empty(&'static str),
}

const ROW_HEIGHT: f32 = 30.;
const SESSIONS_SHOWN: usize = 6;
const KEEP_SESSION_VIEWS: usize = 6;

pub struct Workspace {
    pub store: Entity<Store>,
    settings: Settings,
    pub route: Route,
    views: Vec<Entity<SessionView>>,
    signin: Option<Entity<SignIn>>,
    modal: Option<Modal>,
    rows: Vec<Row>,
    rows_revision: Option<(u64, usize)>,
    show_all: HashSet<String>,
    sidebar_scroll: UniformListScrollHandle,
    focus_handle: FocusHandle,
    authenticating: bool,
    origin: TokenOrigin,
    _subscriptions: Vec<Subscription>,
}

impl Workspace {
    pub fn new(store: Entity<Store>, settings: Settings, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let mut subscriptions = vec![
            cx.observe(&store, |_, _, cx| cx.notify()),
            cx.subscribe_in(&store, window, Self::on_store_event),
            cx.observe_window_appearance(window, |this, window, cx| {
                if this.settings.theme == ThemeChoice::System {
                    cx.set_global(Theme::resolve(ThemeChoice::System, window.appearance()));
                    cx.notify();
                }
            }),
        ];
        subscriptions.shrink_to_fit();
        let mut workspace = Self {
            store,
            route: Route::Home,
            views: Vec::new(),
            signin: None,
            modal: None,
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
        let signin = cx.new(|cx| SignIn::new(server, notice, window, cx));
        self._subscriptions.push(cx.subscribe_in(&signin, window, |this, _, event: &SignInEvent, window, cx| match event {
            SignInEvent::SignedIn { client, origin } => this.signed_in(client.clone(), *origin, window, cx),
        }));
        self.signin = Some(signin);
        self.views.clear();
        cx.notify();
    }

    fn signed_in(&mut self, client: Client, origin: TokenOrigin, window: &mut Window, cx: &mut Context<Self>) {
        let server = client.base.to_string();
        let save = cx.write_credentials(&server, "ent", client.token().as_bytes());
        cx.spawn(async move |this, cx| {
            if let Err(error) = save.await {
                this.update(cx, |this, cx| {
                    this.settings.signed_in = false;
                    this.settings.save();
                    this.store.update(cx, |store, cx| {
                        store.toast(
                            "Signed in for this session only",
                            Some(format!("The system keychain is not available ({error}), so you will sign in again next time.")),
                            true,
                            cx,
                        )
                    });
                })
                .ok();
            }
        })
        .detach();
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
                    self.show_sign_in(Some("Your sign-in expired or was revoked. Sign in again.".into()), window, cx);
                }
            }
            StoreEvent::SessionStarted(session) => {
                self.open_session(session.sandbox_id.clone(), session.id.clone(), window, cx);
            }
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
        self.settings.last_session = Some((sandbox_id, session_id));
        self.settings.save();
        focus_composer(&view, window, cx);
        self.reveal_selection(cx);
        cx.notify();
    }

    fn navigate(&mut self, route: Route, window: &mut Window, cx: &mut Context<Self>) {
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
                }
                self.route = other;
                self.focus_handle.focus(window, cx);
                self.reveal_selection(cx);
                cx.notify();
            }
        }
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
            Route::Sandbox(id) | Route::Session(id, _) => Some(id.clone()),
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
        rows.push(Row::Label("Sandboxes"));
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
            Row::Attention(a, b) | Row::Session(a, b) => Some(Route::Session(a.clone(), b.clone())),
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
        let targets: Vec<Route> = self.rows.iter().filter_map(Self::row_route).collect();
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

    fn set_theme(&mut self, choice: ThemeChoice, window: &mut Window, cx: &mut Context<Self>) {
        self.settings.theme = choice;
        self.settings.save();
        cx.set_global(Theme::resolve(choice, window.appearance()));
        window.refresh();
    }

    fn sign_out(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let server = self.settings.server.clone();
        let revoke = self.origin == TokenOrigin::Browser;
        let client = self.store.read(cx).client.clone();
        if let Some(client) = client.filter(|_| revoke) {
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
        cx.delete_credentials(&server).detach();
        self.store.update(cx, |store, cx| store.disconnect(cx));
        self.settings.signed_in = false;
        self.settings.last_session = None;
        self.settings.save();
        self.route = Route::Home;
        self.modal = None;
        self.show_sign_in(None, window, cx);
    }

    fn open_terminal(&mut self, sandbox_id: Option<String>, cx: &mut Context<Self>) {
        let Some(sandbox) = sandbox_id.and_then(|id| self.store.read(cx).sandbox(&id).cloned()) else {
            self.store.update(cx, |store, cx| store.toast("Pick a sandbox first", None, false, cx));
            return;
        };
        let fallback = self.store.read(cx).dashboard_url(&format!("/sandboxes/{}?tab=terminal", api::escape(&sandbox.name)));
        let name = sandbox.name.clone();
        let task = cx.background_executor().spawn(async move { crate::terminal::open(&name) });
        let store = self.store.clone();
        cx.spawn(async move |_, cx| {
            let opened = task.await;
            store
                .update(cx, |store, cx| match opened {
                    Ok(how) => store.toast(format!("Opened a terminal in {}", sandbox.name), Some(how), false, cx),
                    Err(_) => {
                        cx.open_url(&fallback);
                        store.toast("Opened the terminal in your browser", Some("Install the ent CLI to get a native terminal (ent ssh).".into()), false, cx);
                    }
                });
        })
        .detach();
    }

    fn open_palette(&mut self, previews_only: bool, window: &mut Window, cx: &mut Context<Self>) {
        let items = self.palette_items(previews_only, cx);
        let placeholder = if previews_only { "Open a preview…" } else { "Search sessions, sandboxes and commands…" };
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
            items.push(item("Command", "Jump to what needs you".into(), String::new(), Some("secondary-j"), Command::NextAttention));
            if let Some(sandbox) = current.and_then(|id| store.sandbox(&id)) {
                let name = sandbox.name.clone();
                items.push(item("Sandbox", format!("Open terminal in {name}"), String::new(), Some("secondary-t"), Command::OpenTerminal(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Open desktop of {name}"), "in your browser".into(), None, Command::OpenDesktop(sandbox.id.clone())));
                items.push(item("Sandbox", format!("Rename {name}"), String::new(), None, Command::RenameSandbox(sandbox.id.clone())));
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
            Command::NextAttention => self.next_attention(window, cx),
            Command::OpenSession(a, b) => self.open_session(a, b, window, cx),
            Command::OpenSandbox(id) => self.navigate(Route::Sandbox(id), window, cx),
            Command::StartSandbox(id) => self.store.update(cx, |store, cx| store.start_sandbox(id, cx)),
            Command::StopSandbox(id) => self.store.update(cx, |store, cx| store.stop_sandbox(id, cx)),
            Command::RenameSandbox(id) => self.open_rename(id, window, cx),
            Command::OpenTerminal(id) => self.open_terminal(Some(id), cx),
            Command::OpenDesktop(id) => {
                let store = self.store.read(cx);
                if let Some(sandbox) = store.sandbox(&id) {
                    let url = store.desktop_url(&sandbox.name);
                    cx.open_url(&url);
                }
            }
            Command::OpenPreview(id, port) => self.store.update(cx, |store, cx| store.open_port(id, port, cx)),
            Command::RunRoutine(id) => self.store.update(cx, |store, cx| store.run_routine(id, cx)),
            Command::OpenDashboard => {
                let url = self.store.read(cx).server.clone();
                cx.open_url(&url);
            }
            Command::Quit => cx.quit(),
        }
    }

    fn open_dialog(&mut self, dialog: Entity<Dialog>, window: &mut Window, cx: &mut Context<Self>) {
        self._subscriptions.push(cx.subscribe_in(&dialog, window, |this, _, event: &DialogEvent, window, cx| {
            match event {
                DialogEvent::NewSession { sandbox_id, prompt } => {
                    let (id, prompt) = (sandbox_id.clone(), prompt.clone());
                    this.store.update(cx, |store, cx| {
                        store.toast("Starting Claude…", None, false, cx);
                        store.start_session(id, prompt, cx)
                    });
                }
                DialogEvent::NewSandbox { name, size } => {
                    let (name, size) = (name.clone(), size.clone());
                    let workspace = cx.entity().downgrade();
                    this.store.update(cx, |store, cx| {
                        store.create_sandbox(name, size, cx, move |store, sandbox, cx| {
                            store.toast(format!("Creating {}", sandbox.name), Some("It starts in a few seconds.".into()), false, cx);
                            let id = sandbox.id.clone();
                            workspace
                                .update(cx, |this, cx| {
                                    this.route = Route::Sandbox(id);
                                    cx.notify();
                                })
                                .ok();
                        })
                    });
                }
                DialogEvent::Rename { sandbox_id, name } => {
                    let (id, name) = (sandbox_id.clone(), name.clone());
                    this.store.update(cx, |store, cx| store.rename_sandbox(id, name, cx));
                }
                DialogEvent::Dismiss => {}
            }
            this.close_modal(window, cx);
        }));
        self.modal = Some(Modal::Dialog(dialog));
        cx.notify();
    }

    fn open_new_session(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        let choices: Vec<Choice> = store
            .sandboxes
            .iter()
            .filter(|s| s.running())
            .map(|s| Choice { id: s.id.clone(), label: s.name.clone().into(), detail: SharedString::default() })
            .collect();
        let preferred = self.current_sandbox_id(cx);
        let selected = preferred.and_then(|id| choices.iter().position(|c| c.id == id)).unwrap_or(0);
        let dialog = cx.new(|cx| Dialog::new_session(choices, selected, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn open_new_sandbox(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let sizes = self.store.read(cx).sizes.clone();
        let dialog = cx.new(|cx| Dialog::new_sandbox(&sizes, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn open_rename(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        let name = self.store.read(cx).sandbox(&id).map(|s| s.name.clone()).unwrap_or_default();
        let dialog = cx.new(|cx| Dialog::rename(id, &name, window, cx));
        self.open_dialog(dialog, window, cx);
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
                .when(selected, |d| d.bg(theme.selected))
                .when(!selected, |d| d.hover(|s| s.bg(theme.hover)));
            let element = match &row {
                Row::Label(label) => div()
                    .h(px(ROW_HEIGHT))
                    .px_2()
                    .pt_2()
                    .flex()
                    .items_center()
                    .child(ui::section_label(*label, cx))
                    .into_any_element(),
                Row::Empty(text) => div().h(px(ROW_HEIGHT)).px_2().flex().items_center().text_size(px(12.5)).text_color(theme.faint).child(*text).into_any_element(),
                Row::Attention(sandbox_id, session_id) | Row::Session(sandbox_id, session_id) => {
                    let Some(session) = store.session(sandbox_id, session_id) else {
                        out.push(div().h(px(ROW_HEIGHT)).into_any_element());
                        continue;
                    };
                    let attention = matches!(row, Row::Attention(..));
                    let indicator: AnyElement = if session.needs_you() {
                        ui::dot(theme.warning).into_any_element()
                    } else if session.working || session.starting {
                        ui::dot(theme.accent).into_any_element()
                    } else if session.running {
                        ui::ring(theme.success).into_any_element()
                    } else {
                        ui::ring(theme.faint).into_any_element()
                    };
                    let title: SharedString = session.display_title().to_string().into();
                    let meta: SharedString = if attention { session.sandbox_name.clone().into() } else { crate::time::ago(&session.updated_at).into() };
                    let unread = session.unread && !selected;
                    let route = Route::Session(sandbox_id.clone(), session_id.clone());
                    base.pl(px(if attention { 8. } else { 22. }))
                        .cursor_pointer()
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(div().flex_none().w(px(10.)).flex().justify_center().child(indicator))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .truncate()
                                .text_color(if selected || unread { theme.text } else { theme.muted })
                                .when(unread, |d| d.font_weight(FontWeight::SEMIBOLD))
                                .child(title),
                        )
                        .child(div().flex_none().text_size(px(11.)).text_color(theme.faint).child(meta))
                        .into_any_element()
                }
                Row::Login(id) => {
                    let Some(login) = store.logins.iter().find(|l| &l.id == id).cloned() else {
                        out.push(div().h(px(ROW_HEIGHT)).into_any_element());
                        continue;
                    };
                    let route = Route::Sandbox(login.sandbox_id.clone());
                    base.pl(px(8.))
                        .cursor_pointer()
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(div().flex_none().w(px(10.)).flex().justify_center().child(ui::dot(theme.warning)))
                        .child(div().flex_1().min_w_0().truncate().text_color(theme.text).child(format!("Sign in to {}", login.site)))
                        .child(div().flex_none().text_size(px(11.)).text_color(theme.faint).child(login.sandbox_name.clone()))
                        .into_any_element()
                }
                Row::Sandbox(id) => {
                    let Some(sandbox) = store.sandbox(id) else {
                        out.push(div().h(px(ROW_HEIGHT)).into_any_element());
                        continue;
                    };
                    let collapsed = self.settings.collapsed.contains(id);
                    let running = sandbox.running();
                    let color = ui::sandbox_state_color(&sandbox.state, cx);
                    let count = if running { sessions_of(&store.sessions, id).len() } else { 0 };
                    let toggle_id = id.clone();
                    let route = Route::Sandbox(id.clone());
                    base.cursor_pointer()
                        .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
                        .child(
                            div()
                                .id(("toggle", index))
                                .flex_none()
                                .w(px(10.))
                                .text_size(px(9.))
                                .text_color(theme.faint)
                                .when(running, |d| {
                                    d.child(if collapsed { "▸" } else { "▾" }).on_click(cx.listener(move |this, _, _, cx| {
                                        cx.stop_propagation();
                                        if let Some(i) = this.settings.collapsed.iter().position(|c| c == &toggle_id) {
                                            this.settings.collapsed.remove(i);
                                        } else {
                                            this.settings.collapsed.push(toggle_id.clone());
                                        }
                                        this.settings.save();
                                        this.rows_revision = None;
                                        cx.notify();
                                    }))
                                }),
                        )
                        .child(ui::dot(color))
                        .child(div().flex_1().min_w_0().truncate().font_weight(FontWeight::MEDIUM).text_color(if running { theme.text } else { theme.muted }).child(sandbox.name.clone()))
                        .child(
                            div()
                                .flex_none()
                                .text_size(px(11.))
                                .text_color(theme.faint)
                                .child(if running {
                                    if count > 0 { count.to_string() } else { String::new() }
                                } else {
                                    sandbox.state.clone()
                                }),
                        )
                        .into_any_element()
                }
                Row::More(id, hidden) => {
                    let id = id.clone();
                    base.pl(px(40.))
                        .cursor_pointer()
                        .text_size(px(12.))
                        .text_color(theme.faint)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.show_all.insert(id.clone());
                            this.rows_revision = None;
                            cx.notify();
                        }))
                        .child(format!("Show {hidden} more"))
                        .into_any_element()
                }
            };
            out.push(div().w(px(271.)).px_2().child(element).into_any_element());
        }
        out
    }

    fn render_sidebar(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        self.rebuild_rows(cx);
        let store = self.store.read(cx);
        let host = api::host_of(&store.server);
        let routines_selected = self.route == Route::Routines;
        let home_selected = self.route == Route::Home;
        let attention = store.attention_count();
        div()
            .flex_none()
            .w(px(272.))
            .h_full()
            .flex()
            .flex_col()
            .bg(theme.sidebar)
            .border_r_1()
            .border_color(theme.border)
            .child(
                div()
                    .h(px(48.))
                    .px_4()
                    .flex()
                    .items_center()
                    .gap_2()
                    .border_b_1()
                    .border_color(theme.border)
                    .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("ent"))
                    .child(div().flex_1().min_w_0().truncate().text_size(px(12.)).text_color(theme.faint).child(host))
                    .child(
                        button("sidebar-new", "New")
                            .small()
                            .on_click(cx.listener(|this, _, window, cx| this.open_new_session(window, cx))),
                    ),
            )
            .child(
                div().p_2().flex().flex_col().gap_0p5().child(
                    div()
                        .id("search")
                        .h(px(30.))
                        .px_2()
                        .flex()
                        .items_center()
                        .gap_2()
                        .rounded(px(6.))
                        .border_1()
                        .border_color(theme.border)
                        .bg(theme.app)
                        .cursor_pointer()
                        .hover(|s| s.border_color(theme.border_strong))
                        .on_click(cx.listener(|this, _, window, cx| this.open_palette(false, window, cx)))
                        .child(div().flex_1().text_size(px(12.5)).text_color(theme.faint).child("Search or run a command"))
                        .child(ui::kbd("secondary-k", cx)),
                ),
            )
            .child(
                div()
                    .px_2()
                    .flex()
                    .flex_col()
                    .child(nav_row("nav-home", "Home", home_selected, if attention > 0 { Some(attention.to_string()) } else { None }, &theme).on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Home, window, cx))))
                    .child(
                        nav_row("nav-routines", "Routines", routines_selected, (!store.routines.is_empty()).then(|| store.routines.len().to_string()), &theme)
                            .on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Routines, window, cx))),
                    ),
            )
            .child(
                div().flex_1().min_h_0().overflow_hidden().child(
                    uniform_list("sidebar", self.rows.len(), cx.processor(|this, range, window, cx| this.render_sidebar_rows(range, window, cx)))
                        .track_scroll(&self.sidebar_scroll)
                        .size_full()
                        .pb_2(),
                ),
            )
            .into_any_element()
    }

    fn render_status_bar(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let (color, label): (gpui::Hsla, String) = match &store.link {
            Link::Live => (theme.success, "Live".into()),
            Link::Connecting => (theme.warning, "Connecting…".into()),
            Link::Retrying { attempt, error } => (theme.danger, format!("Reconnecting (attempt {attempt}) · {error}")),
            Link::Idle => (theme.faint, "Offline".into()),
        };
        let user = store.me.as_ref().map(|m| format!("@{}", m.login)).unwrap_or_default();
        div()
            .flex_none()
            .h(px(26.))
            .px_3()
            .flex()
            .items_center()
            .gap_2()
            .border_t_1()
            .border_color(theme.border)
            .bg(theme.sidebar)
            .text_size(px(11.5))
            .text_color(theme.faint)
            .child(ui::dot(color))
            .child(div().min_w_0().truncate().child(label))
            .when_some(store.load_error.clone(), |d, error| d.child(div().text_color(theme.danger).truncate().child(error)))
            .child(div().flex_1())
            .child(user)
            .child(div().child(format!("{} commands", ui::shortcut_label("secondary-k"))))
            .into_any_element()
    }

    fn render_toast(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let theme = *cx.theme();
        let toast = self.store.read(cx).toast.clone()?;
        let store = self.store.clone();
        Some(
            div().absolute().top(px(58.)).right(px(16.)).child(
                div()
                    .id("toast")
                    .max_w(px(380.))
                    .rounded(px(10.))
                    .border_1()
                    .border_color(if toast.error { theme.danger.opacity(0.5) } else { theme.border_strong })
                    .bg(theme.elevated)
                    .shadow_lg()
                    .px_4()
                    .py_3()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .cursor_pointer()
                    .on_click(move |_, _, cx| store.update(cx, |store, cx| store.dismiss_toast(cx)))
                    .child(div().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(if toast.error { theme.danger } else { theme.text }).child(toast.title))
                    .when_some(toast.detail, |d, detail| d.child(div().text_size(px(12.)).text_color(theme.muted).child(detail))),
            )
            .into_any_element(),
        )
    }

    fn render_main(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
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
        }
    }
}

fn focus_composer(view: &Entity<SessionView>, window: &mut Window, cx: &mut App) {
    let handle = view.read(cx).composer().read(cx).focus_handle(cx);
    handle.focus(window, cx);
}

fn nav_row(id: &'static str, label: &'static str, selected: bool, badge: Option<String>, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div()
        .id(id)
        .h(px(ROW_HEIGHT))
        .px_2()
        .flex()
        .items_center()
        .gap_2()
        .rounded(px(6.))
        .text_size(px(13.))
        .cursor_pointer()
        .text_color(if selected { theme.text } else { theme.muted })
        .when(selected, |d| d.bg(theme.selected))
        .when(!selected, |d| d.hover(|s| s.bg(theme.hover)))
        .child(div().flex_1().font_weight(FontWeight::MEDIUM).child(label))
        .when_some(badge, |d, badge| d.child(div().text_size(px(11.)).text_color(theme.faint).child(badge)))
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
        let status = self.render_status_bar(cx);
        let modal = self.modal.as_ref().map(|modal| match modal {
            Modal::Palette(p) => p.clone().into_any_element(),
            Modal::Dialog(d) => d.clone().into_any_element(),
        });
        root.on_action(cx.listener(|this, _: &OpenPalette, window, cx| this.open_palette(false, window, cx)))
            .on_action(cx.listener(|this, _: &OpenPreview, window, cx| this.open_palette(true, window, cx)))
            .on_action(cx.listener(|this, _: &NewSession, window, cx| this.open_new_session(window, cx)))
            .on_action(cx.listener(|this, _: &NewSandbox, window, cx| this.open_new_sandbox(window, cx)))
            .on_action(cx.listener(|this, _: &GoHome, window, cx| this.navigate(Route::Home, window, cx)))
            .on_action(cx.listener(|this, _: &GoRoutines, window, cx| this.navigate(Route::Routines, window, cx)))
            .on_action(cx.listener(|this, _: &ToggleTheme, window, cx| this.toggle_theme(window, cx)))
            .on_action(cx.listener(|this, _: &ToggleSidebar, window, cx| this.run(Command::ToggleSidebar, window, cx)))
            .on_action(cx.listener(|this, _: &Refresh, window, cx| this.run(Command::Refresh, window, cx)))
            .on_action(cx.listener(|this, _: &NextSession, window, cx| this.step_session(1, window, cx)))
            .on_action(cx.listener(|this, _: &PreviousSession, window, cx| this.step_session(-1, window, cx)))
            .on_action(cx.listener(|this, _: &NextAttention, window, cx| this.next_attention(window, cx)))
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
            .child(status)
            .when_some(toast, |d, toast| d.child(toast))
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
