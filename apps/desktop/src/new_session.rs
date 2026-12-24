use std::collections::{BTreeMap, HashMap};
use std::path::PathBuf;

use gpui::{
    App, Context, Entity, EventEmitter, ExternalPaths, FocusHandle, Focusable, FontWeight, PathPromptOptions, SharedString,
    Subscription, Window, actions, anchored, deferred, div, prelude::*, px,
};

use crate::input::{InputEvent, TextInput};
use crate::store::{SessionRequest, SessionTarget, Store};
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon};

actions!(new_session, [PickSandbox, PickFolder, PickModel, Attach, MenuUp, MenuDown, MenuPick, MenuClose]);

pub fn bind_keys(cx: &mut App) {
    let ctx = Some("NewSession");
    cx.bind_keys([
        ui::bind("alt-s", PickSandbox, ctx),
        ui::bind("alt-f", PickFolder, ctx),
        ui::bind("alt-m", PickModel, ctx),
        ui::bind("alt-a", Attach, ctx),
    ]);
    let menu = Some("PickerMenu");
    cx.bind_keys([
        ui::bind("up", MenuUp, menu),
        ui::bind("down", MenuDown, menu),
        ui::bind("enter", MenuPick, menu),
        ui::bind("space", MenuPick, menu),
        ui::bind("escape", MenuClose, menu),
        ui::bind("tab", MenuClose, menu),
    ]);
}

const HOME: &str = "~";
const OTHER_FOLDER: &str = "\u{0}other";
const RECENT_FOLDERS: usize = 5;

#[derive(Clone, Copy, PartialEq)]
enum Pick {
    Sandbox,
    Folder,
    Model,
}

#[derive(Clone, Default)]
pub struct Remembered {
    pub sandbox: Option<String>,
    pub model: Option<String>,
    pub folders: BTreeMap<String, String>,
}

pub enum NewSessionEvent {
    Start(SessionRequest),
    GoSandboxes,
    Cancel,
}

pub struct NewSession {
    store: Entity<Store>,
    prompt: Entity<TextInput>,
    folder_input: Entity<TextInput>,
    remembered: Remembered,
    preferred: Option<String>,
    sandbox: Option<String>,
    folder: Option<String>,
    custom_folder: bool,
    model: Option<String>,
    attachments: Vec<PathBuf>,
    error: Option<SharedString>,
    menu: Option<(Pick, usize)>,
    menu_focus: FocusHandle,
    repos: HashMap<String, Vec<String>>,
    inline: bool,
    _subscriptions: Vec<Subscription>,
}

impl EventEmitter<NewSessionEvent> for NewSession {}

impl NewSession {
    pub fn new(store: Entity<Store>, remembered: Remembered, preferred: Option<String>, inline: bool, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let prompt = cx.new(|cx| TextInput::new(cx, "What should Claude do?").multiline(if inline { 10 } else { 14 }));
        let folder_input = cx.new(|cx| TextInput::new(cx, "~/path/to/project"));
        let subscriptions = vec![
            cx.subscribe_in(&prompt, window, |this: &mut Self, _, event: &InputEvent, _, cx| match event {
                InputEvent::Submit => this.submit(cx),
                InputEvent::Cancel => cx.emit(NewSessionEvent::Cancel),
                InputEvent::Changed => {
                    this.error = None;
                    cx.notify();
                }
                _ => {}
            }),
            cx.subscribe_in(&folder_input, window, |this: &mut Self, _, event: &InputEvent, window, cx| match event {
                InputEvent::Submit => this.focus(window, cx),
                InputEvent::Cancel => cx.emit(NewSessionEvent::Cancel),
                InputEvent::Changed => cx.notify(),
                _ => {}
            }),
            cx.observe(&store, |_, _, cx| cx.notify()),
        ];
        let mut composer = Self {
            store,
            prompt,
            folder_input,
            remembered,
            preferred,
            sandbox: None,
            folder: None,
            custom_folder: false,
            model: None,
            attachments: Vec::new(),
            error: None,
            menu: None,
            menu_focus: cx.focus_handle(),
            repos: HashMap::new(),
            inline,
            _subscriptions: subscriptions,
        };
        composer.load_repos(cx);
        composer
    }

    pub fn focus(&self, window: &mut Window, cx: &mut App) {
        self.prompt.read(cx).focus_handle(cx).focus(window, cx);
    }

    pub fn is_focused(&self, window: &Window, cx: &App) -> bool {
        self.prompt.read(cx).focus_handle(cx).is_focused(window)
    }

    pub fn holds_focus(&self, window: &Window, cx: &App) -> bool {
        self.is_focused(window, cx) || self.folder_input.read(cx).focus_handle(cx).is_focused(window)
    }

    pub fn restore_prompt(&mut self, prompt: String, cx: &mut Context<Self>) {
        if self.prompt.read(cx).text().trim().is_empty() {
            self.prompt.update(cx, |p, cx| p.set_text(prompt, cx));
        }
    }

    fn targets(&self, cx: &App) -> Vec<(SessionTarget, String)> {
        let store = self.store.read(cx);
        let price = crate::store::first_sandbox_price(&store.sizes);
        crate::store::session_targets(&store.sandboxes)
            .into_iter()
            .map(|(target, label)| match (&target, &price) {
                (SessionTarget::New, Some(price)) => (target, format!("{label} · {price}")),
                _ => (target, label),
            })
            .collect()
    }

    fn target(&self, cx: &App) -> Option<(SessionTarget, String)> {
        let targets = self.targets(cx);
        let find = |id: &str| targets.iter().find(|(t, _)| t.sandbox_id() == Some(id)).cloned();
        if let Some(chosen) = self.sandbox.as_deref() {
            if let Some(found) = targets.iter().find(|(t, _)| t.key() == chosen) {
                return Some(found.clone());
            }
        }
        if let Some(found) = self.preferred.as_deref().and_then(find) {
            return Some(found);
        }
        if let Some(found) = self.remembered.sandbox.as_deref().and_then(find) {
            return Some(found);
        }
        let store = self.store.read(cx);
        let running = |t: &SessionTarget| matches!(t, SessionTarget::Running(_));
        store
            .sessions
            .iter()
            .find_map(|s| targets.iter().find(|(t, _)| running(t) && t.sandbox_id() == Some(s.sandbox_id.as_str())).cloned())
            .or_else(|| targets.first().cloned())
    }

    fn sandbox_id(&self, cx: &App) -> Option<String> {
        self.target(cx).and_then(|(t, _)| t.sandbox_id().map(str::to_string))
    }

    fn recent_folders(&self, sandbox_id: &str, cx: &App) -> Vec<String> {
        let mut found: Vec<String> = Vec::new();
        for session in self.store.read(cx).sessions.iter().filter(|s| s.sandbox_id == sandbox_id && !s.cwd.is_empty()) {
            let path = ui::short_path(&session.cwd);
            if !found.contains(&path) {
                found.push(path);
            }
            if found.len() == RECENT_FOLDERS {
                break;
            }
        }
        found
    }

    fn folder(&self, cx: &App) -> String {
        if self.custom_folder {
            let typed = self.folder_input.read(cx).text().trim().to_string();
            return if typed.is_empty() { HOME.to_string() } else { typed };
        }
        if let Some(folder) = &self.folder {
            return folder.clone();
        }
        let Some(sandbox_id) = self.sandbox_id(cx) else { return HOME.to_string() };
        self.remembered.folders.get(&sandbox_id).cloned().or_else(|| self.recent_folders(&sandbox_id, cx).into_iter().next()).unwrap_or_else(|| HOME.to_string())
    }

    fn folder_choices(&self, cx: &App) -> Vec<(String, String)> {
        let mut paths: Vec<String> = Vec::new();
        if let Some(id) = self.sandbox_id(cx) {
            paths.extend(self.recent_folders(&id, cx));
            paths.extend(self.repos.get(&id).cloned().unwrap_or_default());
        }
        paths.push(HOME.to_string());
        let mut unique: Vec<String> = Vec::new();
        for path in paths {
            if !path.is_empty() && !unique.contains(&path) {
                unique.push(path);
            }
        }
        let current = self.folder(cx);
        if !self.custom_folder && !unique.contains(&current) {
            unique.insert(0, current);
        }
        let mut choices: Vec<(String, String)> = unique.into_iter().map(|p| (p.clone(), if p == HOME { "~ home".to_string() } else { p })).collect();
        choices.push((OTHER_FOLDER.to_string(), "Other folder…".to_string()));
        choices
    }

    fn load_repos(&mut self, cx: &mut Context<Self>) {
        let Some((SessionTarget::Running(id), _)) = self.target(cx) else { return };
        if self.repos.contains_key(&id) {
            return;
        }
        self.repos.insert(id.clone(), Vec::new());
        let path = format!("{}/folders", crate::api::sandbox_path(&id));
        let task = self.store.update(cx, |store, cx| store.call(cx, move |c| c.get::<crate::api::SessionFolders>(&path)));
        cx.spawn(async move |this, cx| {
            let found = task.await;
            this.update(cx, |this, cx| {
                match found {
                    Ok(found) => {
                        this.repos.insert(id, found.folders.iter().map(|p| ui::short_path(p)).collect());
                    }
                    Err(_) => {
                        this.repos.remove(&id);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn default_model(&self, cx: &App) -> String {
        self.store.read(cx).session_model().unwrap_or_default()
    }

    fn model_choices(&self, cx: &App) -> Vec<(String, String)> {
        crate::models::model_values(&self.default_model(cx))
    }

    fn model(&self, cx: &App) -> String {
        let choices = self.model_choices(cx);
        let known = |m: &String| choices.iter().any(|c| &c.0 == m);
        self.model
            .clone()
            .or_else(|| self.remembered.model.as_deref().map(crate::models::choice).filter(known))
            .unwrap_or_else(|| crate::models::choice(&self.default_model(cx)))
    }

    fn choices(&self, pick: Pick, cx: &App) -> Vec<(String, String)> {
        match pick {
            Pick::Sandbox => self.targets(cx).into_iter().map(|(t, label)| (t.key(), label)).collect(),
            Pick::Folder => self.folder_choices(cx),
            Pick::Model => self.model_choices(cx),
        }
    }

    fn current(&self, pick: Pick, cx: &App) -> String {
        match pick {
            Pick::Sandbox => self.target(cx).map(|(t, _)| t.key()).unwrap_or_default(),
            Pick::Folder if self.custom_folder => OTHER_FOLDER.to_string(),
            Pick::Folder => self.folder(cx),
            Pick::Model => self.model(cx),
        }
    }

    fn open_menu(&mut self, pick: Pick, window: &mut Window, cx: &mut Context<Self>) {
        if self.menu.is_some_and(|(open, _)| open == pick) {
            self.close_menu(window, cx);
            return;
        }
        let choices = self.choices(pick, cx);
        if choices.len() < 2 {
            return;
        }
        let current = self.current(pick, cx);
        let index = choices.iter().position(|c| c.0 == current).unwrap_or(0);
        self.menu = Some((pick, index));
        self.menu_focus.focus(window, cx);
        cx.notify();
    }

    fn close_menu(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.menu.take().is_some() {
            if self.custom_folder {
                self.folder_input.read(cx).focus_handle(cx).focus(window, cx);
            } else {
                self.focus(window, cx);
            }
            cx.notify();
        }
    }

    fn step_menu(&mut self, delta: isize, cx: &mut Context<Self>) {
        let Some((pick, index)) = self.menu else { return };
        let count = self.choices(pick, cx).len() as isize;
        if count == 0 {
            return;
        }
        self.menu = Some((pick, (index as isize + delta).rem_euclid(count) as usize));
        cx.notify();
    }

    fn choose(&mut self, pick: Pick, value: String, window: &mut Window, cx: &mut Context<Self>) {
        match pick {
            Pick::Sandbox => {
                self.sandbox = Some(value);
                self.preferred = None;
                self.error = None;
                if self.folder.is_some() && !self.custom_folder {
                    self.folder = None;
                }
                self.load_repos(cx);
            }
            Pick::Folder => {
                self.custom_folder = value == OTHER_FOLDER;
                if !self.custom_folder {
                    self.folder = Some(value);
                }
            }
            Pick::Model => self.model = Some(value),
        }
        self.close_menu(window, cx);
    }

    fn pick_highlighted(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some((pick, index)) = self.menu else { return };
        if let Some((value, _)) = self.choices(pick, cx).get(index).cloned() {
            self.choose(pick, value, window, cx);
        }
    }

    fn attach(&mut self, cx: &mut Context<Self>) {
        let paths = cx.prompt_for_paths(PathPromptOptions { files: true, directories: false, multiple: true, prompt: Some("Attach".into()) });
        cx.spawn(async move |this, cx| {
            let picked = paths.await;
            this.update(cx, |this, cx| match picked {
                Ok(Ok(Some(paths))) => this.add_files(paths, cx),
                Ok(Err(error)) => {
                    log::warn!("file picker failed: {error}");
                    this.error = Some("Could not open the file picker. Drop the files onto the box instead.".into());
                    cx.notify();
                }
                _ => {}
            })
            .ok();
        })
        .detach();
    }

    fn add_files(&mut self, paths: impl IntoIterator<Item = PathBuf>, cx: &mut Context<Self>) {
        for path in paths {
            if path.is_file() && !self.attachments.contains(&path) {
                self.attachments.push(path);
            }
        }
        self.error = None;
        cx.notify();
    }

    fn submit(&mut self, cx: &mut Context<Self>) {
        if !self.store.read(cx).loaded && !self.store.read(cx).has_cached_data() {
            self.error = Some("Your sandboxes are still loading.".into());
            cx.notify();
            return;
        }
        let Some((target, _)) = self.target(cx) else {
            self.error = Some("Start a sandbox first.".into());
            cx.notify();
            return;
        };
        let prompt = self.prompt.read(cx).text().trim().to_string();
        if prompt.is_empty() && self.attachments.is_empty() {
            self.error = Some("Write what Claude should do.".into());
            cx.notify();
            return;
        }
        let request = SessionRequest {
            target,
            prompt,
            model: self.model(cx),
            cwd: self.folder(cx),
            files: std::mem::take(&mut self.attachments),
        };
        if let Some(id) = request.target.sandbox_id() {
            self.remembered.sandbox = Some(id.to_string());
            self.remembered.folders.insert(id.to_string(), request.cwd.clone());
        }
        self.remembered.model = Some(request.model.clone());
        self.error = None;
        self.prompt.update(cx, |p, cx| p.set_text("", cx));
        cx.emit(NewSessionEvent::Start(request));
        cx.notify();
    }

    fn picker(&self, id: &'static str, pick: Pick, which: Icon, shortcut: &'static str, show_keys: bool, cx: &mut Context<Self>) -> gpui::AnyElement {
        let theme = *cx.theme();
        let choices = self.choices(pick, cx);
        let current = self.current(pick, cx);
        let loading = pick != Pick::Model && !self.store.read(cx).loaded && !self.store.read(cx).has_cached_data();
        let label = if loading {
            if pick == Pick::Sandbox { if self.store.read(cx).load_error.is_some() { "No sandbox".to_string() } else { "Loading…".to_string() } } else { "Folder".to_string() }
        } else if pick == Pick::Folder && self.custom_folder {
            let typed = self.folder_input.read(cx).text().trim().to_string();
            if typed.is_empty() { "Other folder…".to_string() } else { typed }
        } else {
            choices.iter().find(|c| c.0 == current).map(|c| c.1.clone()).unwrap_or_else(|| if pick == Pick::Sandbox { "Choose a sandbox".into() } else { current.clone() })
        };
        let choosable = !loading && choices.len() > 1;
        let open = self.menu.filter(|(p, _)| *p == pick).map(|(_, i)| i);
        let title: SharedString = format!("{} ({})", match pick {
            Pick::Sandbox => "Sandbox",
            Pick::Folder => "Folder",
            Pick::Model => "Model",
        }, ui::shortcut_label(shortcut)).into();
        let button = div()
            .id(id)
            .h(px(26.))
            .px_2()
            .flex()
            .items_center()
            .gap_1p5()
            .rounded_full()
            .border_1()
            .border_color(theme.border)
            .text_size(px(12.5))
            .text_color(theme.muted)
            .when(open.is_some(), |d| d.bg(theme.selected))
            .when(choosable, |d| {
                d.cursor_pointer()
                    .hover(|s| s.bg(theme.hover))
                    .tooltip(move |_, cx| cx.new(|_| crate::workspace::OwnedTip(title.clone())).into())
                    .on_click(cx.listener(move |this, _, window, cx| this.open_menu(pick, window, cx)))
            })
            .child(ui::icon(which, 13., theme.muted))
            .child(div().max_w(px(220.)).truncate().child(label))
            .when(choosable, |d| d.child(ui::icon(Icon::ChevronDown, 11., theme.faint)))
            .when(choosable && show_keys, |d| d.child(ui::kbd(shortcut, cx)));
        let mut wrapper = div().flex().flex_col().child(button);
        if let Some(highlighted) = open {
            wrapper = wrapper.child(deferred(anchored().child(self.menu_list(pick, choices, current, highlighted, &theme, cx))).with_priority(1));
        }
        wrapper.into_any_element()
    }

    fn menu_list(&self, pick: Pick, choices: Vec<(String, String)>, current: String, highlighted: usize, theme: &Theme, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *theme;
        div()
            .id("picker-menu")
            .key_context("PickerMenu")
            .track_focus(&self.menu_focus)
            .on_action(cx.listener(|this, _: &MenuUp, _, cx| this.step_menu(-1, cx)))
            .on_action(cx.listener(|this, _: &MenuDown, _, cx| this.step_menu(1, cx)))
            .on_action(cx.listener(|this, _: &MenuPick, window, cx| this.pick_highlighted(window, cx)))
            .on_action(cx.listener(|this, _: &MenuClose, window, cx| this.close_menu(window, cx)))
            .on_mouse_down_out(cx.listener(|this, _, window, cx| this.close_menu(window, cx)))
            .mt(px(30.))
            .min_w(px(200.))
            .max_w(px(360.))
            .max_h(px(320.))
            .overflow_y_scroll()
            .p_1()
            .rounded(px(10.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_lg()
            .flex()
            .flex_col()
            .children(choices.into_iter().enumerate().map(move |(i, (value, label))| {
                let selected = value == current;
                let chosen = value.clone();
                div()
                    .id(("picker-choice", i))
                    .h(px(30.))
                    .px_2p5()
                    .flex()
                    .items_center()
                    .gap_2()
                    .rounded(px(6.))
                    .cursor_pointer()
                    .text_size(px(13.))
                    .text_color(theme.text)
                    .when(i == highlighted, |d| d.bg(theme.selected))
                    .hover(|s| s.bg(theme.hover))
                    .on_click(cx.listener(move |this, _, window, cx| this.choose(pick, chosen.clone(), window, cx)))
                    .child(div().flex_1().min_w_0().truncate().child(label))
                    .when(selected, |d| d.child(ui::icon(Icon::Check, 13., theme.muted)))
            }))
    }
}

impl Focusable for NewSession {
    fn focus_handle(&self, cx: &App) -> FocusHandle {
        self.prompt.read(cx).focus_handle(cx)
    }
}

impl Render for NewSession {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let targets = self.targets(cx);
        if targets.is_empty() && self.store.read(cx).loaded {
            return div()
                .w_full()
                .p_5()
                .rounded(px(14.))
                .border_1()
                .border_color(theme.border)
                .flex()
                .items_center()
                .gap_3()
                .child(ui::icon(Icon::Sandbox, 18., theme.muted))
                .child(div().flex_1().text_size(px(13.5)).text_color(theme.muted).child("No sandbox is running. Claude sessions run inside one."))
                .child(ui::button("ns-go-sandboxes", "Go to sandboxes").small().on_click(cx.listener(|_, _, _, cx| cx.emit(NewSessionEvent::GoSandboxes))))
                .into_any_element();
        }
        // On a Mac, Option writes characters into the prompt, so it shows no picker keys there, as the dashboard does.
        let show_keys = !cfg!(target_os = "macos")
            && window.modifiers().alt
            && self.holds_focus(window, cx);
        let ready = !self.prompt.read(cx).text().trim().is_empty() || !self.attachments.is_empty();
        let focused = self.is_focused(window, cx);
        let target = self.target(cx);
        let loaded = self.store.read(cx).loaded || self.store.read(cx).has_cached_data();
        let load_error = self.store.read(cx).load_error.clone();
        let sandboxes_failed = !loaded && load_error.is_some();
        let note: Option<String> = if sandboxes_failed {
            None
        } else if !loaded {
            Some("Loading your sandboxes…".to_string())
        } else { match target.as_ref().map(|(t, label)| (t.clone(), label.clone())) {
            Some((SessionTarget::Stopped(_), label)) => Some(format!("{} is stopped. It starts when you send your first message.", label.trim_end_matches(" (stopped)"))),
            Some((SessionTarget::New, _)) => Some(match crate::store::first_sandbox_price(&self.store.read(cx).sizes) {
                Some(price) => format!("You have no sandbox yet. A small one ({price}) is created when you send."),
                None => "You have no sandbox yet. A small one is created when you send.".to_string(),
            }),
            _ => None,
        } };
        let attachments = self.attachments.clone();
        let sandbox_picker = self.picker("ns-sandbox", Pick::Sandbox, Icon::Sandbox, "alt-s", show_keys, cx);
        let folder_picker = self.picker("ns-folder", Pick::Folder, Icon::Folder, "alt-f", show_keys, cx);
        let model_picker = self.picker("ns-model", Pick::Model, Icon::Sparkles, "alt-m", show_keys, cx);
        let attach_tip: SharedString = format!("Attach files ({})", ui::shortcut_label("alt-a")).into();
        div()
            .key_context("NewSession")
            .on_action(cx.listener(|this, _: &PickSandbox, window, cx| this.open_menu(Pick::Sandbox, window, cx)))
            .on_action(cx.listener(|this, _: &PickFolder, window, cx| this.open_menu(Pick::Folder, window, cx)))
            .on_action(cx.listener(|this, _: &PickModel, window, cx| this.open_menu(Pick::Model, window, cx)))
            .on_action(cx.listener(|this, _: &Attach, _, cx| this.attach(cx)))
            .on_modifiers_changed(cx.listener(|_, _, _, cx| cx.notify()))
            .w_full()
            .flex()
            .flex_col()
            .gap_2()
            .child(
                div()
                    .id("ns-box")
                    .w_full()
                    .rounded(px(14.))
                    .border_1()
                    .border_color(if focused { theme.link.opacity(0.85) } else { theme.border_strong })
                    .bg(theme.surface)
                    .shadow_sm()
                    .px_3p5()
                    .pt_3()
                    .pb_2p5()
                    .flex()
                    .flex_col()
                    .gap_2p5()
                    .drag_over::<ExternalPaths>(move |s, _, _, _| s.border_color(theme.accent))
                    .on_drop(cx.listener(|this, paths: &ExternalPaths, _, cx| this.add_files(paths.paths().iter().cloned(), cx)))
                    .child(
                        div()
                            .min_h(px(if self.inline { 52. } else { 96. }))
                            .text_size(px(14.5))
                            .line_height(px(21.))
                            .text_color(theme.text)
                            .cursor_text()
                            .on_mouse_down(gpui::MouseButton::Left, cx.listener(|this, _, window, cx| this.focus(window, cx)))
                            .child(self.prompt.clone()),
                    )
                    .when(!attachments.is_empty(), |d| {
                        d.child(div().flex().flex_wrap().gap_1p5().children(attachments.iter().enumerate().map(|(i, path)| {
                            let name = path.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_default();
                            div()
                                .id(("ns-attachment", i))
                                .h(px(26.))
                                .pl_2()
                                .pr_1()
                                .flex()
                                .items_center()
                                .gap_1p5()
                                .rounded(px(7.))
                                .bg(theme.field)
                                .text_size(px(12.5))
                                .text_color(theme.text)
                                .child(ui::icon(Icon::Paperclip, 12., theme.muted))
                                .child(div().max_w(px(200.)).truncate().child(name))
                                .child(
                                    div()
                                        .id(("ns-attachment-remove", i))
                                        .size(px(18.))
                                        .rounded(px(4.))
                                        .flex()
                                        .items_center()
                                        .justify_center()
                                        .cursor_pointer()
                                        .hover(|s| s.bg(theme.hover))
                                        .child(ui::icon(Icon::X, 11., theme.muted))
                                        .on_click(cx.listener(move |this, _, _, cx| {
                                            if i < this.attachments.len() {
                                                this.attachments.remove(i);
                                            }
                                            cx.notify();
                                        })),
                                )
                        })))
                    })
                    .when(self.custom_folder, |d| {
                        d.child(
                            div()
                                .h(px(30.))
                                .px_2p5()
                                .flex()
                                .items_center()
                                .gap_2()
                                .rounded(px(8.))
                                .bg(theme.field)
                                .child(ui::icon(Icon::Folder, 13., theme.muted))
                                .child(div().flex_1().text_size(px(13.)).text_color(theme.text).child(self.folder_input.clone())),
                        )
                    })
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(
                                div()
                                    .id("ns-attach")
                                    .flex_none()
                                    .size(px(26.))
                                    .rounded_full()
                                    .border_1()
                                    .border_color(theme.border)
                                    .flex()
                                    .items_center()
                                    .justify_center()
                                    .cursor_pointer()
                                    .hover(|s| s.bg(theme.hover))
                                    .tooltip(move |_, cx| cx.new(|_| crate::workspace::OwnedTip(attach_tip.clone())).into())
                                    .on_click(cx.listener(|this, _, _, cx| this.attach(cx)))
                                    .child(ui::icon(Icon::Paperclip, 13., theme.muted)),
                            )
                            .when(show_keys, |d| d.child(ui::kbd("alt-a", cx)))
                            .child(div().flex_1().min_w_0().flex().flex_wrap().gap_1p5().child(sandbox_picker).child(folder_picker).child(model_picker))
                            .child(div().flex_none().child(ui::kbd("enter", cx)))
                            .child(
                                ui::button("ns-start", "Start")
                                    .icon(Icon::ArrowUp)
                                    .small()
                                    .primary()
                                    .disabled(!ready)
                                    .on_click(cx.listener(|this, _, _, cx| this.submit(cx))),
                            ),
                    ),
            )
            .when_some(note, |d, note| d.child(div().px_1().text_size(px(12.5)).text_color(theme.muted).child(note)))
            .when(sandboxes_failed, |d| {
                d.child(
                    div()
                        .px_1()
                        .flex()
                        .items_center()
                        .gap_2()
                        .text_size(px(12.5))
                        .text_color(theme.muted)
                        .child(ui::icon(Icon::Alert, 13., theme.muted))
                        .child("Could not load your sandboxes.")
                        .child(ui::button("ns-sandboxes-retry", "Try again").small().ghost().on_click(cx.listener(|this, _, _, cx| this.store.update(cx, |store, cx| store.reload(cx))))),
                )
            })
            .when_some(self.error.clone(), |d, error| d.child(div().px_1().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).text_color(theme.danger).child(error)))
            .into_any_element()
    }
}
