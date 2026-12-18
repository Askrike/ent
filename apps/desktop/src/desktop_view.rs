use std::cell::Cell;
use std::collections::HashMap;
use std::rc::Rc;
use std::sync::Arc;

use futures::StreamExt as _;
use gpui::{
    AnyElement, App, AppContext as _, Bounds, ClipboardItem, Context, Corners, Entity, FocusHandle, Focusable, FontWeight, KeyUpEvent,
    KeystrokeEvent, Modifiers, ModifiersChangedEvent, MouseButton, MouseDownEvent, MouseMoveEvent, MouseUpEvent, Pixels,
    Point, RenderImage, ScrollDelta, ScrollEvent, SharedString, Subscription, Task, Window, canvas, div, point, prelude::*,
    px, size,
};

use crate::store::Store;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};
use crate::vnc::{self, Connection, Feed, Input, Status, Throughput};
use crate::workspace::Workspace;

const RELEASE_KEYS: &str = "ctrl-alt-shift-escape";
const SCROLL_STEP: f32 = 40.;

const KEYSYM_SHIFT: u32 = 0xffe1;
const KEYSYM_CONTROL: u32 = 0xffe3;
const KEYSYM_ALT: u32 = 0xffe9;
const DESKTOP_HINT: &str = "1920×1080 XFCE with Chrome. Claude Code can drive this browser through its browser MCP.";
const KEYSYM_SUPER: u32 = 0xffeb;

pub struct DesktopView {
    store: Entity<Store>,
    pub sandbox_id: String,
    connection: Option<Connection>,
    image: Option<Arc<RenderImage>>,
    status: Status,
    throughput: Throughput,
    focus_handle: FocusHandle,
    release_focus: FocusHandle,
    image_bounds: Rc<Cell<Option<Bounds<Pixels>>>>,
    view_bounds: Rc<Cell<Option<Bounds<Pixels>>>>,
    actual_size: bool,
    pan: Rc<Cell<(f32, f32)>>,
    buttons: u8,
    pointer: (u16, u16),
    held_keys: HashMap<String, u32>,
    modifiers: Modifiers,
    scroll: Point<f32>,
    shared_clipboard: Option<String>,
    outside_clipboard: Option<String>,
    feed_task: Option<Task<()>>,
    _subscriptions: Vec<Subscription>,
}

impl DesktopView {
    pub fn new(store: Entity<Store>, sandbox_id: String, release_focus: FocusHandle, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let focus_handle = cx.focus_handle();
        let view = cx.weak_entity();
        let subscriptions = vec![
            cx.intercept_keystrokes(move |event, window, cx| {
                view.update(cx, |this, cx| this.intercept(event, window, cx)).ok();
            }),
            cx.on_blur(&focus_handle, window, |this, _, cx| {
                this.release_all();
                cx.notify();
            }),
            cx.on_focus(&focus_handle, window, |this, _, cx| {
                this.sync_clipboard_in(cx);
                cx.notify();
            }),
            cx.observe(&store, |this, _, cx| this.sync_with_sandbox(cx)),
            cx.on_release(|this, cx| {
                if let Some(image) = this.image.take() {
                    cx.drop_image(image, None);
                }
            }),
        ];
        let mut view = Self {
            store,
            sandbox_id,
            connection: None,
            image: None,
            status: Status::Connecting,
            throughput: Throughput::default(),
            focus_handle,
            release_focus,
            image_bounds: Rc::new(Cell::new(None)),
            view_bounds: Rc::new(Cell::new(None)),
            actual_size: false,
            pan: Rc::new(Cell::new((0.5, 0.5))),
            buttons: 0,
            pointer: (0, 0),
            held_keys: HashMap::new(),
            modifiers: Modifiers::default(),
            scroll: Point::default(),
            shared_clipboard: None,
            outside_clipboard: None,
            feed_task: None,
            _subscriptions: subscriptions,
        };
        view.sync_with_sandbox(cx);
        view
    }

    fn sandbox_running(&self, cx: &App) -> bool {
        self.store.read(cx).any_sandbox(&self.sandbox_id).is_some_and(|s| s.running())
    }

    fn sync_with_sandbox(&mut self, cx: &mut Context<Self>) {
        let running = self.sandbox_running(cx);
        if running && self.connection.is_none() {
            self.connect(cx);
        } else if !running && self.connection.is_some() {
            self.connection = None;
            self.feed_task = None;
            self.throughput = Throughput::default();
            if let Some(image) = self.image.take() {
                cx.drop_image(image, None);
            }
            cx.notify();
        }
    }

    fn connect(&mut self, cx: &mut Context<Self>) {
        let Some(client) = self.store.read(cx).client.clone() else { return };
        let (connection, mut feed) = Connection::open(&client, &self.sandbox_id);
        self.connection = Some(connection);
        self.shared_clipboard = None;
        self.outside_clipboard = None;
        self.status = Status::Connecting;
        self.feed_task = Some(cx.spawn(async move |this, cx| {
            while let Some(first) = feed.next().await {
                let mut batch = vec![first];
                while let Ok(more) = feed.try_recv() {
                    batch.push(more);
                }
                if this.update(cx, |this, cx| this.apply(batch, cx)).is_err() {
                    break;
                }
            }
        }));
    }

    fn apply(&mut self, batch: Vec<Feed>, cx: &mut Context<Self>) {
        for feed in batch {
            match feed {
                Feed::Status(status) => self.status = status,
                Feed::Throughput(throughput) => self.throughput = throughput,
                Feed::Frame => {}
                Feed::Clipboard(text) => self.copied_in_sandbox(text, cx),
            }
        }
        cx.notify();
    }

    fn copied_in_sandbox(&mut self, text: String, cx: &mut Context<Self>) {
        if text.is_empty() || self.shared_clipboard.as_ref() == Some(&text) {
            return;
        }
        cx.write_to_clipboard(ClipboardItem::new_string(text.clone()));
        self.outside_clipboard = Some(text.clone());
        self.shared_clipboard = Some(text);
    }

    fn system_clipboard_text(cx: &App) -> Option<String> {
        cx.read_from_clipboard().and_then(|item| item.text()).filter(|text| !text.is_empty())
    }

    fn sync_clipboard_in(&mut self, cx: &App) {
        if self.connection.is_none() {
            return;
        }
        let Some(text) = Self::system_clipboard_text(cx) else { return };
        if self.outside_clipboard.as_ref() == Some(&text) {
            return;
        }
        self.outside_clipboard = Some(text.clone());
        if self.shared_clipboard.as_ref() != Some(&text) {
            self.shared_clipboard = Some(text.clone());
            self.send(Input::Clipboard(text));
        }
    }

    fn paste_into_sandbox(&mut self, cx: &App) {
        let Some(text) = Self::system_clipboard_text(cx) else { return };
        self.outside_clipboard = Some(text.clone());
        self.shared_clipboard = Some(text.clone());
        self.send(Input::Clipboard(text));
    }

    fn send(&self, input: Input) {
        if let Some(connection) = &self.connection {
            connection.send(input);
        }
    }

    fn screen_size(&self) -> Option<(u32, u32)> {
        let size = self.image.as_ref()?.size(0);
        Some((size.width.0.max(0) as u32, size.height.0.max(0) as u32))
    }

    fn to_screen(&self, position: Point<Pixels>) -> Option<(u16, u16)> {
        let bounds = self.image_bounds.get()?;
        let (width, height) = self.screen_size()?;
        if bounds.size.width <= px(0.) || bounds.size.height <= px(0.) {
            return None;
        }
        let fx = (position.x - bounds.origin.x) / bounds.size.width;
        let fy = (position.y - bounds.origin.y) / bounds.size.height;
        let x = (fx * width as f32).floor().clamp(0., width.saturating_sub(1) as f32);
        let y = (fy * height as f32).floor().clamp(0., height.saturating_sub(1) as f32);
        Some((x as u16, y as u16))
    }

    fn follow_pointer(&mut self, position: Point<Pixels>, cx: &mut Context<Self>) {
        if !self.actual_size {
            return;
        }
        let Some(bounds) = self.view_bounds.get() else { return };
        if bounds.size.width <= px(0.) || bounds.size.height <= px(0.) {
            return;
        }
        let fx = ((position.x - bounds.origin.x) / bounds.size.width).clamp(0., 1.);
        let fy = ((position.y - bounds.origin.y) / bounds.size.height).clamp(0., 1.);
        let previous = self.pan.get();
        if (previous.0 - fx).abs() > 0.002 || (previous.1 - fy).abs() > 0.002 {
            self.pan.set((fx, fy));
            cx.notify();
        }
    }

    fn move_pointer(&mut self, position: Point<Pixels>) {
        if let Some(pointer) = self.to_screen(position) {
            self.pointer = pointer;
        }
        self.send(Input::Pointer { x: self.pointer.0, y: self.pointer.1, buttons: self.buttons });
    }

    fn mouse_down(&mut self, event: &MouseDownEvent, window: &mut Window, cx: &mut Context<Self>) {
        if !self.focus_handle.is_focused(window) {
            self.focus_handle.focus(window, cx);
        }
        self.sync_clipboard_in(cx);
        self.sync_modifiers(event.modifiers);
        self.buttons |= button_bit(event.button);
        self.move_pointer(event.position);
        cx.stop_propagation();
    }

    fn mouse_up(&mut self, event: &MouseUpEvent, _: &mut Window, _: &mut Context<Self>) {
        let bit = button_bit(event.button);
        if self.buttons & bit == 0 {
            return;
        }
        self.buttons &= !bit;
        self.move_pointer(event.position);
    }

    fn mouse_move(&mut self, event: &MouseMoveEvent, _: &mut Window, cx: &mut Context<Self>) {
        self.follow_pointer(event.position, cx);
        self.move_pointer(event.position);
    }

    fn scroll_wheel(&mut self, event: &ScrollEvent, window: &mut Window, cx: &mut Context<Self>) {
        cx.stop_propagation();
        if let Some(pointer) = self.to_screen(event.position) {
            self.pointer = pointer;
        }
        let steps = match event.delta {
            ScrollDelta::Lines(lines) => {
                self.scroll = Point::default();
                point(lines.x, lines.y)
            }
            ScrollDelta::Pixels(pixels) => {
                let _ = window;
                self.scroll.x += f32::from(pixels.x) / SCROLL_STEP;
                self.scroll.y += f32::from(pixels.y) / SCROLL_STEP;
                let whole = point(self.scroll.x.trunc(), self.scroll.y.trunc());
                self.scroll.x -= whole.x;
                self.scroll.y -= whole.y;
                whole
            }
        };
        let clicks = |amount: f32| (amount.abs().round() as u32).min(10);
        let vertical = if steps.y > 0. { vnc::WHEEL_UP } else { vnc::WHEEL_DOWN };
        let horizontal = if steps.x > 0. { vnc::WHEEL_LEFT } else { vnc::WHEEL_RIGHT };
        for (bit, count) in [(vertical, clicks(steps.y)), (horizontal, clicks(steps.x))] {
            for _ in 0..count {
                let (x, y) = self.pointer;
                self.send(Input::Pointer { x, y, buttons: self.buttons | bit });
                self.send(Input::Pointer { x, y, buttons: self.buttons });
            }
        }
    }

    fn sync_modifiers(&mut self, modifiers: Modifiers) {
        let pairs = [
            (self.modifiers.shift, modifiers.shift, KEYSYM_SHIFT),
            (self.modifiers.control, modifiers.control, KEYSYM_CONTROL),
            (self.modifiers.alt, modifiers.alt, KEYSYM_ALT),
            (self.modifiers.platform, modifiers.platform, KEYSYM_SUPER),
        ];
        for down in [false, true] {
            for (before, after, keysym) in pairs {
                if before != after && after == down {
                    self.send(Input::Key { keysym, down });
                }
            }
        }
        self.modifiers = modifiers;
    }

    fn release_all(&mut self) {
        for (_, keysym) in std::mem::take(&mut self.held_keys) {
            self.send(Input::Key { keysym, down: false });
        }
        self.sync_modifiers(Modifiers::default());
        if self.buttons != 0 {
            self.buttons = 0;
            let (x, y) = self.pointer;
            self.send(Input::Pointer { x, y, buttons: 0 });
        }
    }

    fn release_keyboard(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.release_all();
        self.release_focus.focus(window, cx);
        cx.notify();
    }

    fn intercept(&mut self, event: &KeystrokeEvent, window: &mut Window, cx: &mut Context<Self>) {
        if self.connection.is_none() || !self.focus_handle.is_focused(window) {
            return;
        }
        let keystroke = &event.keystroke;
        if keystroke.is_modifier_key() || keystroke.key.is_empty() {
            return;
        }
        cx.stop_propagation();
        let modifiers = keystroke.modifiers;
        if keystroke.key == "escape" && modifiers.control && modifiers.alt && modifiers.shift {
            self.release_keyboard(window, cx);
            return;
        }
        let modifiers = if clipboard_shortcut(&keystroke.key, modifiers) {
            if keystroke.key == "v" {
                self.paste_into_sandbox(cx);
            }
            Modifiers { control: true, platform: false, ..modifiers }
        } else {
            modifiers
        };
        self.sync_modifiers(modifiers);
        let Some(keysym) = keysym_for(&keystroke.key, keystroke.key_char.as_deref(), modifiers) else { return };
        self.held_keys.insert(keystroke.key.clone(), keysym);
        self.send(Input::Key { keysym, down: true });
    }

    fn key_up(&mut self, event: &KeyUpEvent, window: &mut Window, cx: &mut Context<Self>) {
        if !self.focus_handle.is_focused(window) {
            return;
        }
        cx.stop_propagation();
        let keystroke = &event.keystroke;
        let keysym = self
            .held_keys
            .remove(&keystroke.key)
            .or_else(|| keysym_for(&keystroke.key, keystroke.key_char.as_deref(), keystroke.modifiers));
        if let Some(keysym) = keysym {
            self.send(Input::Key { keysym, down: false });
        }
    }

    fn modifiers_changed(&mut self, event: &ModifiersChangedEvent, window: &mut Window, _: &mut Context<Self>) {
        if self.focus_handle.is_focused(window) {
            self.sync_modifiers(event.modifiers);
        }
    }

    fn open_in_browser(&self, cx: &mut App) {
        let Some(name) = self.store.read(cx).any_sandbox(&self.sandbox_id).map(|s| s.name.clone()) else { return };
        self.store.update(cx, |store, cx| store.open_dashboard(&crate::store::desktop_path(&name), cx));
    }

    fn status_label(&self, running: bool, theme: &Theme) -> (SharedString, gpui::Hsla) {
        if !running {
            return ("Stopped".into(), theme.faint);
        }
        match &self.status {
            Status::Connecting | Status::Reconnecting(_) => ("Connecting…".into(), theme.link),
            Status::Live => ("Connected".into(), theme.success),
            Status::Unavailable(_) | Status::Failed(_) => ("Disconnected".into(), theme.danger),
        }
    }

    fn reconnect(&mut self, cx: &mut Context<Self>) {
        self.connection = None;
        self.connect(cx);
        cx.notify();
    }

    fn render_toolbar(&self, name: SharedString, running: bool, focused: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let (label, color) = self.status_label(running, &theme);
        let mut detail: Vec<String> = Vec::new();
        if running && self.status == Status::Live {
            if let Some((width, height)) = self.screen_size().filter(|size| *size != (1920, 1080)) {
                detail.push(format!("{width}×{height}"));
            }
            if self.throughput.updates_per_second > 0. || self.throughput.bytes_per_second > 0. {
                detail.push(format_rate(self.throughput.bytes_per_second));
            }
        }
        let hint: SharedString = if !running || self.status != Status::Live {
            SharedString::default()
        } else if focused {
            "Typing goes to the sandbox".into()
        } else {
            "Click the screen to type into it".into()
        };
        let actual = self.actual_size;
        div()
            .id("desktop-toolbar")
            .flex_none()
            .h(px(crate::workspace::TOOLBAR_HEIGHT))
            .px_4()
            .flex()
            .items_center()
            .gap_3()
            .border_b_1()
            .border_color(theme.border)
            .on_click(|event, window, _| {
                if event.click_count() == 2 {
                    window.titlebar_double_click();
                }
            })
            .child(
                div()
                    .flex_1()
                    .min_w(px(150.))
                    .flex()
                    .flex_col()
                    .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).truncate().child(name))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1()
                            .text_size(px(11.5))
                            .text_color(theme.faint)
                            .child(div().id("desktop-hint").truncate().child(DESKTOP_HINT).tooltip(|_, cx| cx.new(|_| crate::workspace::Tip(DESKTOP_HINT)).into()))
                            .children(detail.into_iter().map(|d| div().flex_none().flex().gap_1().child("·").child(d))),
                    ),
            )
            .when(!hint.is_empty(), |d| d.child(div().min_w_0().truncate().text_size(px(12.)).text_color(theme.faint).child(hint)))
            .child(ui::chip(label, color))
            .when(focused && running, |d| {
                d.child(
                    button("desktop-release", "Release keyboard")
                        .small()
                        .shortcut(RELEASE_KEYS)
                        .on_click(cx.listener(|this, _, window, cx| this.release_keyboard(window, cx))),
                )
            })
            .when(running && self.status == Status::Live, |d| {
                d.child(
                    ui::icon_button("desktop-refresh", Icon::Restart, &theme)
                        .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Redraw the whole screen")).into())
                        .on_click(cx.listener(|this, _, _, _| this.send(Input::FullRefresh))),
                )
            })
            .child(button("desktop-reconnect", "Reconnect").icon(Icon::Restart).small().disabled(!running).on_click(cx.listener(|this, _, _, cx| this.reconnect(cx))))
            .child(
                div().id("desktop-actual-size-tip").tooltip(move |_, cx| cx.new(|_| crate::workspace::Tip(if actual { "Fit the desktop to the screen" } else { "Actual size: move the pointer to look around" })).into()).child(
                    button("desktop-actual-size", if actual { "Fit" } else { "Actual size" })
                        .icon(if actual { Icon::Minimize } else { Icon::Eye })
                        .small()
                        .disabled(!running)
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.actual_size = !this.actual_size;
                            this.pan.set((0.5, 0.5));
                            cx.notify();
                        })),
                ),
            )
            .child(button("desktop-fullscreen", "Fullscreen").icon(Icon::Maximize).small().disabled(!running).on_click(|_, window, _| window.toggle_fullscreen()))
            .child(
                ui::icon_button("desktop-browser", Icon::External, &theme)
                    .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Open this desktop in your browser")).into())
                    .on_click(cx.listener(|this, _, _, cx| this.open_in_browser(cx))),
            )
            .into_any_element()
    }

    fn render_overlay(&self, running: bool, busy: bool, cx: &mut Context<Self>) -> Option<AnyElement> {
        let theme = *cx.theme();
        let (title, detail, action): (&str, String, Option<AnyElement>) = if !running {
            let id = self.sandbox_id.clone();
            let store = self.store.clone();
            (
                "This sandbox is stopped",
                "Start it to see its desktop.".into(),
                Some(
                    button("desktop-start", if busy { "Starting…" } else { "Start sandbox" })
                        .icon(Icon::Play)
                        .primary()
                        .disabled(busy)
                        .on_click(move |_, _, cx| store.update(cx, |store, cx| store.start_sandbox(id.clone(), cx)))
                        .into_any_element(),
                ),
            )
        } else {
            match &self.status {
                Status::Live if self.image.is_some() => return None,
                Status::Live | Status::Connecting => ("Connecting to the desktop…", String::new(), None),
                Status::Reconnecting(message) if self.image.is_none() => ("Connecting to the desktop…", message.clone(), None),
                Status::Reconnecting(_) => return None,
                Status::Unavailable(message) => ("The desktop is not available", format!("{message} Trying again…"), None),
                Status::Failed(message) => (
                    "Could not open the desktop",
                    message.clone(),
                    Some(
                        button("desktop-retry", "Try again")
                            .on_click(cx.listener(|this, _, _, cx| this.reconnect(cx)))
                            .into_any_element(),
                    ),
                ),
            }
        };
        Some(
            div()
                .absolute()
                .inset_0()
                .bg(theme.page)
                .child(ui::empty_state(title.to_string(), detail, action, cx))
                .into_any_element(),
        )
    }
}

fn clipboard_shortcut(key: &str, modifiers: Modifiers) -> bool {
    if modifiers.alt || !(modifiers.control || modifiers.platform) {
        return false;
    }
    match key {
        "v" => true,
        "c" | "x" => cfg!(target_os = "macos") && modifiers.platform,
        _ => false,
    }
}

fn format_rate(bytes_per_second: f64) -> String {
    if bytes_per_second >= 1024. * 1024. {
        format!("{:.1} MB/s", bytes_per_second / (1024. * 1024.))
    } else {
        format!("{:.0} KB/s", bytes_per_second / 1024.)
    }
}

fn button_bit(button: MouseButton) -> u8 {
    match button {
        MouseButton::Left => vnc::BUTTON_LEFT,
        MouseButton::Middle => vnc::BUTTON_MIDDLE,
        MouseButton::Right => vnc::BUTTON_RIGHT,
        MouseButton::Navigate(_) => 0,
    }
}

fn actual_bounds(bounds: Bounds<Pixels>, width: f32, height: f32, pan: (f32, f32)) -> Bounds<Pixels> {
    let shift = |available: Pixels, wanted: f32, fraction: f32| {
        let available = f32::from(available);
        if wanted <= available { (available - wanted) / 2. } else { (available - wanted) * fraction }
    };
    let origin = point(bounds.origin.x + px(shift(bounds.size.width, width, pan.0)), bounds.origin.y + px(shift(bounds.size.height, height, pan.1)));
    Bounds::new(origin, size(px(width), px(height)))
}

fn fit(bounds: Bounds<Pixels>, width: f32, height: f32) -> Bounds<Pixels> {
    let scale = (f32::from(bounds.size.width) / width).min(f32::from(bounds.size.height) / height);
    let fitted = size(px(width * scale), px(height * scale));
    let origin = point(
        bounds.origin.x + (bounds.size.width - fitted.width) / 2.,
        bounds.origin.y + (bounds.size.height - fitted.height) / 2.,
    );
    Bounds::new(origin, fitted)
}

pub fn keysym_for(key: &str, key_char: Option<&str>, modifiers: Modifiers) -> Option<u32> {
    let named = match key {
        "backspace" => Some(0xff08),
        "tab" => Some(0xff09),
        "enter" => Some(0xff0d),
        "escape" => Some(0xff1b),
        "delete" => Some(0xffff),
        "home" => Some(0xff50),
        "left" => Some(0xff51),
        "up" => Some(0xff52),
        "right" => Some(0xff53),
        "down" => Some(0xff54),
        "pageup" => Some(0xff55),
        "pagedown" => Some(0xff56),
        "end" => Some(0xff57),
        "insert" => Some(0xff63),
        "menu" => Some(0xff67),
        "space" => Some(0x20),
        "shift" => Some(KEYSYM_SHIFT),
        "control" => Some(KEYSYM_CONTROL),
        "alt" => Some(KEYSYM_ALT),
        "platform" => Some(KEYSYM_SUPER),
        _ => None,
    };
    if named.is_some() {
        return named;
    }
    if let Some(number) = key.strip_prefix('f').and_then(|n| n.parse::<u32>().ok()) {
        if (1..=35).contains(&number) {
            return Some(0xffbe + number - 1);
        }
    }
    let typed = key_char.filter(|_| !modifiers.control && !modifiers.alt && !modifiers.platform);
    let text = typed.unwrap_or(key);
    let mut chars = text.chars();
    let first = chars.next()?;
    if chars.next().is_some() {
        return None;
    }
    let code = first as u32;
    Some(match code {
        0x20..=0x7e | 0xa0..=0xff => code,
        _ => 0x0100_0000 | code,
    })
}

impl Focusable for DesktopView {
    fn focus_handle(&self, _: &App) -> FocusHandle {
        self.focus_handle.clone()
    }
}

impl Render for DesktopView {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        if let Some(frame) = self.connection.as_ref().and_then(|c| c.take_frame()) {
            if let Some(previous) = self.image.replace(frame) {
                window.drop_image(previous).ok();
            }
        }
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let sandbox = store.any_sandbox(&self.sandbox_id).cloned();
        let busy = store.busy.contains(&self.sandbox_id) || sandbox.as_ref().is_some_and(|s| s.busy());
        let Some(sandbox) = sandbox else {
            return div()
                .size_full()
                .bg(theme.page)
                .child(ui::empty_state("Sandbox not found", "It may have been deleted.", None, cx))
                .into_any_element();
        };
        let running = sandbox.running();
        let focused = self.focus_handle.is_focused(window);
        let toolbar = self.render_toolbar(sandbox.name.clone().into(), running, focused, cx);
        let overlay = self.render_overlay(running, busy, cx);
        let image = self.image.clone().filter(|_| running);
        let image_bounds = self.image_bounds.clone();
        let view_bounds = self.view_bounds.clone();
        let actual = self.actual_size;
        let pan = self.pan.get();
        let screen = canvas(
            |_, _, _| {},
            move |bounds, _, window, _| {
                view_bounds.set(Some(bounds));
                let Some(image) = image else {
                    image_bounds.set(None);
                    return;
                };
                let size = image.size(0);
                if size.width.0 <= 0 || size.height.0 <= 0 {
                    return;
                }
                let target = if actual { actual_bounds(bounds, size.width.0 as f32 / window.scale_factor(), size.height.0 as f32 / window.scale_factor(), pan) } else { fit(bounds, size.width.0 as f32, size.height.0 as f32) };
                image_bounds.set(Some(target));
                window.paint_image(target, target, Corners::default(), image, 0, false).ok();
            },
        )
        .size_full();
        div()
            .size_full()
            .flex()
            .flex_col()
            .bg(theme.page)
            .child(toolbar)
            .child(
                div()
                    .id("desktop-screen")
                    .key_context("DesktopScreen")
                    .track_focus(&self.focus_handle)
                    .flex_1()
                    .min_h_0()
                    .relative()
                    .overflow_hidden()
                    .bg(theme.sidebar)
                    .on_mouse_down(MouseButton::Left, cx.listener(Self::mouse_down))
                    .on_mouse_down(MouseButton::Right, cx.listener(Self::mouse_down))
                    .on_mouse_down(MouseButton::Middle, cx.listener(Self::mouse_down))
                    .on_mouse_down_out(cx.listener(|this, _, window, cx| {
                        if this.focus_handle.is_focused(window) {
                            this.release_keyboard(window, cx);
                        }
                    }))
                    .on_mouse_up(MouseButton::Left, cx.listener(Self::mouse_up))
                    .on_mouse_up(MouseButton::Right, cx.listener(Self::mouse_up))
                    .on_mouse_up(MouseButton::Middle, cx.listener(Self::mouse_up))
                    .on_mouse_up_out(MouseButton::Left, cx.listener(Self::mouse_up))
                    .on_mouse_up_out(MouseButton::Right, cx.listener(Self::mouse_up))
                    .on_mouse_up_out(MouseButton::Middle, cx.listener(Self::mouse_up))
                    .on_mouse_move(cx.listener(Self::mouse_move))
                    .on_scroll(cx.listener(Self::scroll_wheel))
                    .on_key_up(cx.listener(Self::key_up))
                    .on_modifiers_changed(cx.listener(Self::modifiers_changed))
                    .child(screen)
                    .when_some(overlay, |d, overlay| d.child(overlay)),
            )
            .into_any_element()
    }
}

impl Workspace {
    pub fn render_desktop(&mut self, id: &str, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let current = self.desktop.as_ref().filter(|view| view.read(cx).sandbox_id == id).cloned();
        let view = match current {
            Some(view) => view,
            None => {
                let store = self.store.clone();
                let release = self.focus_handle(cx);
                let id = id.to_string();
                let view = cx.new(|cx| DesktopView::new(store, id, release, window, cx));
                self.desktop = Some(view.clone());
                view
            }
        };
        view.into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pastes_with_ctrl_or_cmd_v_but_not_alt() {
        assert!(clipboard_shortcut("v", Modifiers { control: true, ..Modifiers::default() }));
        assert!(clipboard_shortcut("v", Modifiers { platform: true, shift: true, ..Modifiers::default() }));
        assert!(!clipboard_shortcut("v", Modifiers { control: true, alt: true, ..Modifiers::default() }));
        assert!(!clipboard_shortcut("v", Modifiers::default()));
        assert!(!clipboard_shortcut("c", Modifiers { control: true, ..Modifiers::default() }));
        assert_eq!(clipboard_shortcut("c", Modifiers { platform: true, ..Modifiers::default() }), cfg!(target_os = "macos"));
    }
}
