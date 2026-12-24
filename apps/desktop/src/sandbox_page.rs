use std::collections::{HashMap, HashSet};
use std::time::Duration;

use gpui::{AnyElement, Context, Entity, FontWeight, Hsla, SharedString, Subscription, Task, Window, canvas, div, point, prelude::*, px};
use serde_json::json;

use crate::api::{self, Sandbox, Stats, UsageSample};
use crate::input::TextInput;
use crate::palette::Command;
use crate::parts;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

#[derive(Clone, Copy, PartialEq, Default)]
pub enum SandboxTab {
    #[default]
    Overview,
    Terminal,
    Desktop,
    Ports,
    Memory,
}

const TABS: [(SandboxTab, &str, Icon); 5] = [
    (SandboxTab::Overview, "Overview", Icon::Sandbox),
    (SandboxTab::Terminal, "Terminal", Icon::Terminal),
    (SandboxTab::Desktop, "Desktop", Icon::Monitor),
    (SandboxTab::Ports, "Ports", Icon::Link),
    (SandboxTab::Memory, "Memory", Icon::Bot),
];

const RANGES: [(usize, &str, f64); 3] = [(0, "1h", 3600.), (1, "6h", 6. * 3600.), (2, "24h", 24. * 3600.)];

#[derive(Default)]
pub struct SandboxUi {
    pub id: String,
    pub tab: SandboxTab,
    pub range: usize,
    pub usage: Vec<UsageSample>,
    pub stats: Option<Stats>,
    pub stats_error: Option<String>,
    pub polling: Option<Task<()>>,
    pub tool_busy: HashSet<String>,
    pub auto_stop_open: bool,
    pub auto_stop_busy: bool,
    pub admin_busy: bool,
    pub windows_cli: Option<bool>,
    pub setup_log_open: bool,
    pub port_input: Option<Entity<TextInput>>,
    pub port_public: bool,
    pub port_tcp: bool,
    pub port_busy: HashSet<u16>,
    pub port_flipping: HashSet<u16>,
    pub port_pending: bool,
    pub port_error: Option<String>,
    pub signed: HashMap<u16, String>,
    pub copied: Option<String>,
    pub listening_loaded: bool,
    pub memories: Option<crate::sandbox_tabs::Memories>,
    pub memories_error: Option<String>,
    pub memories_loading: bool,
    pub memories_for: Option<String>,
    pub memory_query: Option<Entity<TextInput>>,
    pub memory_open: HashSet<String>,
    pub more_folders_open: bool,
    pub subscriptions: Vec<Subscription>,
}

impl SandboxUi {
    pub fn shows_desktop(&self, route: &Route) -> bool {
        matches!(route, Route::Sandbox(id) if *id == self.id) && self.tab == SandboxTab::Desktop
    }

    fn reset(&mut self, id: &str) {
        let range = self.range;
        let windows_cli = self.windows_cli;
        *self = SandboxUi { id: id.to_string(), range, windows_cli, ..Default::default() };
    }
}

pub fn state_label(state: &str) -> String {
    match state {
        "pending" => "Pending",
        "creating" => "Creating",
        "starting" => "Starting",
        "running" => "Running",
        "stopping" => "Stopping",
        "moving" => "Moving",
        "stopped" => "Stopped",
        "deleting" => "Deleting",
        "error" => "Error",
        other => return other.to_string(),
    }
    .to_string()
}

fn status_pill(sandbox: &Sandbox, cx: &gpui::App) -> impl IntoElement {
    let theme = cx.theme();
    if sandbox.worker_offline && sandbox.state != "error" {
        return ui::chip("Worker offline", theme.warning).into_any_element();
    }
    ui::chip(state_label(&sandbox.state), ui::sandbox_state_color(&sandbox.state, cx)).into_any_element()
}

pub fn reachable(sandbox: &Sandbox) -> bool {
    sandbox.running() && !sandbox.worker_offline
}

fn can_fork(sandbox: &Sandbox) -> bool {
    !sandbox.worker_offline && (sandbox.state == "running" || sandbox.state == "stopped")
}

pub fn human_auto_stop(seconds: f64) -> String {
    if seconds <= 0. {
        return "never".into();
    }
    let minutes = (seconds / 60.).round() as i64;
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

fn auto_stop_seconds(value: &str) -> f64 {
    if value.is_empty() || value == "never" {
        return 0.;
    }
    let mut total = 0.;
    let mut number = String::new();
    for c in value.chars() {
        if c.is_ascii_digit() {
            number.push(c);
        } else {
            let unit = match c {
                'd' => 86400.,
                'h' => 3600.,
                'm' => 60.,
                's' => 1.,
                _ => 0.,
            };
            total += number.parse::<f64>().unwrap_or(0.) * unit;
            number.clear();
        }
    }
    total
}

fn auto_stop_label(value: &str) -> String {
    if value == "never" { "Never".into() } else { format!("After {} idle", human_auto_stop(auto_stop_seconds(value))) }
}

fn auto_stop_options(current: &str) -> Vec<(String, String)> {
    let mut values: Vec<String> = ["never", "30m", "1h", "2h", "4h", "8h", "1d", "3d", "7d", "30d"].iter().map(|s| s.to_string()).collect();
    if !current.is_empty() && !values.iter().any(|v| v == current) {
        values.push(current.to_string());
        values.sort_by(|a, b| match (a.as_str(), b.as_str()) {
            ("never", _) => std::cmp::Ordering::Less,
            (_, "never") => std::cmp::Ordering::Greater,
            _ => auto_stop_seconds(a).total_cmp(&auto_stop_seconds(b)),
        });
    }
    values.into_iter().map(|v| (auto_stop_label(&v), v)).collect()
}

pub fn auto_stop_summary(sandbox: &Sandbox) -> String {
    let seconds = sandbox.auto_stop_seconds as f64;
    let base = if seconds > 0. { format!("Stops after {} idle", human_auto_stop(seconds)) } else { "Never stops by itself".into() };
    match sandbox.auto_stop_from.as_str() {
        "user" => format!("{base} (your default)"),
        "server" => format!("{base} (server default)"),
        _ => base,
    }
}

fn default_auto_stop_label(sandbox: &Sandbox) -> String {
    let seconds = match (sandbox.auto_stop_from.as_str(), sandbox.auto_stop_default_seconds) {
        ("sandbox", None) => return "Default".into(),
        ("sandbox", Some(fallback)) => fallback as f64,
        _ => sandbox.auto_stop_seconds as f64,
    };
    format!("Default ({})", if seconds > 0. { format!("after {} idle", human_auto_stop(seconds)) } else { "never".into() })
}

pub fn idle_note(sandbox: &Sandbox) -> Option<String> {
    if sandbox.state != "running" || sandbox.auto_stop_seconds == 0 {
        return None;
    }
    let since = crate::time::parse_rfc3339(sandbox.idle_since.as_deref()?)?;
    let idle = (crate::time::now() - since).max(0) as f64;
    (idle >= 60.).then(|| format!("Idle for {}", human_auto_stop(idle)))
}

fn deletion_notice(sandbox: &Sandbox) -> Option<String> {
    if sandbox.state != "stopped" || !sandbox.delete_warning {
        return None;
    }
    let day = crate::time::day_label(sandbox.delete_at.as_deref()?)?;
    Some(format!("Deleted on {day} unless started"))
}

fn offline_host(sandbox: &Sandbox) -> String {
    if sandbox.node_name.is_empty() { "The machine this sandbox runs on".into() } else { sandbox.node_name.clone() }
}

static TOOLS: [(&str, &str, Icon, &str); 4] = [
    ("browser", "Browser", Icon::Globe, "Playwright drives the Chrome window on the desktop. agent-browser and playwright-cli add WebKit and Firefox, for Safari and Firefox bugs."),
    ("devtools", "Chrome DevTools", Icon::Wrench, "Console with stack traces, network requests, performance traces, Lighthouse audits and device emulation on the same Chrome."),
    ("android", "Android", Icon::Phone, "An Android 14 phone inside the sandbox, started on demand and mirrored on the desktop. Claude drives it with agent-device."),
    ("desktop", "Desktop", Icon::Monitor, "Sees the whole screen and uses the mouse and keyboard, so Claude can operate any app, not only the browser."),
];

pub fn merge_usage(existing: &mut Vec<UsageSample>, incoming: Vec<UsageSample>, now: f64) {
    let last = existing.last().map(|s| s.t).unwrap_or(f64::NEG_INFINITY);
    existing.extend(incoming.into_iter().filter(|s| s.t > last));
    let cutoff = now - RANGES[2].2;
    existing.retain(|s| s.t >= cutoff);
}

fn chart_points(points: &[(f64, f64)], from: f64, to: f64) -> Vec<Vec<(f64, f64)>> {
    let span = (to - from).max(1.);
    let bucket = (span / 240.).max(10.);
    let mut peaks: Vec<(f64, f64)> = Vec::new();
    for &(t, v) in points.iter().filter(|(t, _)| *t >= from) {
        let index = ((t - from) / bucket).floor();
        match peaks.last_mut() {
            Some(last) if ((last.0 - from) / bucket).floor() == index => {
                if v > last.1 {
                    *last = (t, v);
                }
            }
            _ => peaks.push((t, v)),
        }
    }
    let gap = (30_f64).max(bucket * 3.);
    let mut segments: Vec<Vec<(f64, f64)>> = Vec::new();
    for point in peaks {
        match segments.last_mut() {
            Some(segment) if point.0 - segment.last().map(|p| p.0).unwrap_or(point.0) <= gap => segment.push(point),
            _ => segments.push(vec![point]),
        }
    }
    segments
}

fn sparkline(points: Vec<(f64, f64)>, from: f64, to: f64, max: f64, color: Hsla) -> impl IntoElement {
    canvas(
        |_, _, _| {},
        move |bounds, _, window, _| {
            let ceiling = points.iter().map(|p| p.1).fold(max, f64::max).max(1.);
            let span = (to - from).max(1.);
            let width = f32::from(bounds.size.width);
            let height = f32::from(bounds.size.height);
            let x = |t: f64| bounds.origin.x + px(((t - from) / span) as f32 * width);
            let y = |v: f64| bounds.origin.y + px(height - (v.max(0.) / ceiling) as f32 * height);
            for segment in chart_points(&points, from, to) {
                if segment.len() < 2 {
                    continue;
                }
                let mut area = gpui::PathBuilder::fill();
                area.move_to(point(x(segment[0].0), bounds.origin.y + bounds.size.height));
                for p in &segment {
                    area.line_to(point(x(p.0), y(p.1)));
                }
                area.line_to(point(x(segment[segment.len() - 1].0), bounds.origin.y + bounds.size.height));
                area.close();
                if let Ok(path) = area.build() {
                    window.paint_path(path, color.opacity(0.14));
                }
                let mut line = gpui::PathBuilder::stroke(px(1.5));
                line.move_to(point(x(segment[0].0), y(segment[0].1)));
                for p in &segment[1..] {
                    line.line_to(point(x(p.0), y(p.1)));
                }
                if let Ok(path) = line.build() {
                    window.paint_path(path, color);
                }
            }
        },
    )
    .w_full()
    .h(px(56.))
}

fn meter_head(icon: Icon, label: &'static str, value: SharedString, detail: SharedString, theme: &Theme) -> gpui::Div {
    div()
        .flex()
        .items_baseline()
        .gap_2()
        .child(div().flex_1().flex().items_center().gap_1p5().text_size(px(12.)).text_color(theme.muted).child(ui::icon(icon, 13., theme.muted)).child(label))
        .child(div().flex().items_baseline().gap_1().child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(value)).child(div().text_size(px(12.)).text_color(theme.faint).child(detail)))
}

fn usage_card(theme: &Theme) -> gpui::Div {
    div().flex_1().min_w_0().rounded(px(10.)).border_1().border_color(theme.border).bg(theme.surface).px_3p5().py_3().flex().flex_col().gap_2()
}

fn bar(fraction: f64, theme: &Theme) -> gpui::Div {
    let fraction = fraction.clamp(0., 1.) as f32;
    let color = if fraction > 0.9 { theme.danger } else if fraction > 0.75 { theme.warning } else { theme.accent };
    div().h(px(5.)).w_full().rounded_full().bg(theme.field).child(div().h_full().w(gpui::relative(fraction)).rounded_full().bg(color))
}

impl Workspace {
    pub fn ensure_sandbox_ui(&mut self, id: &str, cx: &mut Context<Self>) {
        if self.sandbox_ui.id != id {
            self.sandbox_ui.reset(id);
        }
        let running = self.store.read(cx).any_sandbox(id).is_some_and(reachable);
        if !running {
            if self.sandbox_ui.polling.is_some() {
                self.sandbox_ui.polling = None;
                self.sandbox_ui.stats = None;
                self.sandbox_ui.usage.clear();
            }
            return;
        }
        if self.sandbox_ui.polling.is_some() {
            return;
        }
        let id = id.to_string();
        self.sandbox_ui.polling = Some(cx.spawn(async move |this, cx| {
            loop {
                let Ok(Some(task)) = this.update(cx, |this, cx| {
                    let here = this.route == Route::Sandbox(id.clone()) && this.store.read(cx).any_sandbox(&id).is_some_and(reachable);
                    if !here {
                        this.sandbox_ui.polling = None;
                        return None;
                    }
                    if this.sandbox_ui.tab == SandboxTab::Ports {
                        this.store.update(cx, |store, cx| store.load_listening(id.clone(), cx));
                        this.sandbox_ui.listening_loaded = true;
                    }
                    let from = this.sandbox_ui.usage.last().map(|s| s.t).unwrap_or(0.);
                    let path = format!("{}/stats?usageFrom={}", api::sandbox_path(&id), from as i64);
                    Some(parts::request(&this.store, cx, move |c| c.get::<Stats>(&path)))
                }) else {
                    return;
                };
                let result = task.await;
                let keep = this.update(cx, |this, cx| {
                    if this.sandbox_ui.id != id {
                        return false;
                    }
                    match result {
                        Ok(mut stats) => {
                            let samples = std::mem::take(&mut stats.usage);
                            merge_usage(&mut this.sandbox_ui.usage, samples, crate::time::now() as f64);
                            this.store.update(cx, |store, _| {
                                store.record_stats(id.clone(), stats.clone());
                            });
                            this.sandbox_ui.stats = Some(stats);
                            this.sandbox_ui.stats_error = None;
                        }
                        Err(error) => this.sandbox_ui.stats_error = Some(error.message),
                    }
                    cx.notify();
                    true
                });
                if !matches!(keep, Ok(true)) {
                    return;
                }
                cx.background_executor().timer(Duration::from_secs(5)).await;
            }
        }));
    }

    pub fn select_sandbox_tab(&mut self, tab: SandboxTab, window: &mut Window, cx: &mut Context<Self>) {
        self.sandbox_ui.tab = tab;
        if tab == SandboxTab::Ports {
            let id = self.sandbox_ui.id.clone();
            if self.store.read(cx).any_sandbox(&id).is_some_and(reachable) {
                self.store.update(cx, |store, cx| store.load_listening(id, cx));
                self.sandbox_ui.listening_loaded = true;
            }
        }
        if tab == SandboxTab::Memory {
            self.load_memories(false, cx);
        }
        if tab != SandboxTab::Desktop {
            self.desktop = None;
        }
        let _ = window;
        cx.notify();
    }

    pub fn flash_copied(&mut self, key: String, cx: &mut Context<Self>) {
        self.sandbox_ui.copied = Some(key.clone());
        cx.notify();
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_millis(1600)).await;
            this.update(cx, |this, cx| {
                if this.sandbox_ui.copied.as_deref() == Some(key.as_str()) {
                    this.sandbox_ui.copied = None;
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
    }

    pub fn patch_sandbox(&mut self, id: String, body: serde_json::Value, done: impl FnOnce(&mut Workspace, Result<Sandbox, String>, &mut Context<Workspace>) + 'static, cx: &mut Context<Self>) {
        let path = api::sandbox_path(&id);
        let task = parts::request(&self.store, cx, move |c| c.patch::<Sandbox>(&path, body));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                let result = match result {
                    Ok(sandbox) => {
                        this.store.update(cx, |store, cx| store.upsert_sandbox(sandbox.clone(), cx));
                        Ok(sandbox)
                    }
                    Err(error) => Err(error.message),
                };
                done(this, result, cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub fn open_fork(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(sandbox) = self.store.read(cx).any_sandbox(&id).cloned() else { return };
        let dialog = cx.new(|cx| crate::dialogs::Dialog::fork(id, sandbox.name.clone(), sandbox.running(), window, cx));
        self.open_dialog(dialog, window, cx);
    }

    pub fn open_delete_sandbox(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(sandbox) = self.store.read(cx).any_sandbox(&id).cloned() else { return };
        let offline = sandbox.worker_offline.then(|| offline_host(&sandbox));
        let dialog = cx.new(|cx| crate::dialogs::Dialog::delete(id, sandbox.name.clone(), offline, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn leave_sandbox(&mut self, sandbox: Sandbox, window: &mut Window, cx: &mut Context<Self>) {
        let owner = if sandbox.owner.is_empty() { "its owner".to_string() } else { sandbox.owner.clone() };
        let body = format!("You lose access to this sandbox until {owner} shares it with you again. Nothing in it changes.");
        self.confirm(
            format!("Leave {}?", sandbox.name),
            body,
            "Leave sandbox",
            true,
            move |this, _, cx| {
                let path = format!("{}/membership", api::sandbox_path(&sandbox.id));
                let task = parts::request(&this.store, cx, move |c| c.delete(&path));
                let name = sandbox.name.clone();
                let id = sandbox.id.clone();
                cx.spawn(async move |this, cx| {
                    let result = task.await;
                    this.update(cx, |this, cx| {
                        match result {
                            Ok(()) => {
                                this.store.update(cx, |store, cx| {
                                    store.sandboxes.retain(|s| s.id != id);
                                    store.sessions.retain(|s| s.sandbox_id != id);
                                    store.toast(format!("You left {name}"), None, false, cx);
                                });
                                this.route = Route::Sandboxes;
                            }
                            Err(error) => this.store.update(cx, |store, cx| store.toast("Could not leave", Some(error.message), true, cx)),
                        }
                        cx.notify();
                    })
                    .ok();
                })
                .detach();
            },
            window,
            cx,
        );
    }

    pub fn sandbox_header(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let busy = sandbox.busy() || store.busy.contains(&sandbox.id);
        let shared = !sandbox.access.is_empty();
        let owns = !shared;
        let can_use = sandbox.access != "view";
        let running = sandbox.running();
        let mut sub = parts::size_summary(sandbox.cpus, sandbox.memory_mb, sandbox.disk_gb);
        let worker = if sandbox.node_name.is_empty() { "unknown worker".to_string() } else { sandbox.node_name.clone() };
        sub.push_str(&format!("\u{a0}on\u{a0}{worker}"));
        if reachable(sandbox) {
            if let Some(up) = sandbox.started_at.as_deref().and_then(parts::since) {
                sub.push_str(&format!("\u{a0}· up {up}"));
            }
        }
        if sandbox.copied_bytes > 0 {
            sub.push_str(&format!("\u{a0}· {} copied", parts::format_copied(sandbox.copied_bytes)));
        }
        let id = sandbox.id.clone();
        let mut actions = div().flex().flex_wrap().gap_2();
        if owns {
            let id = id.clone();
            actions = actions.child(button("sb-share", "Share").icon(Icon::Users).on_click(cx.listener(move |this, _, window, cx| this.open_share(id.clone(), window, cx))));
        }
        if can_use {
            if sandbox.state == "stopped" || sandbox.state == "error" {
                let id = id.clone();
                actions = actions.child(
                    div()
                        .id("sb-start-tip")
                        .when(sandbox.worker_offline, |d| d.tooltip(|_, cx| cx.new(|_| crate::workspace::Tip(crate::pages::WORKER_OFFLINE_TIP)).into()))
                        .child(button("sb-start", "Start").icon(Icon::Play).primary().disabled(busy || sandbox.worker_offline).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StartSandbox(id.clone()), window, cx)))),
                );
            } else {
                let id = id.clone();
                let can_stop = sandbox.state == "running" || sandbox.state == "starting";
                actions = actions.child(
                    button("sb-stop", "Stop").icon(Icon::Stop).disabled(store.busy.contains(&sandbox.id) || !can_stop || sandbox.worker_offline).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StopSandbox(id.clone()), window, cx))),
                );
            }
            let restart_id = id.clone();
            actions = actions.child(
                button("sb-restart", "Restart").icon(Icon::Restart).disabled(busy || !running || sandbox.worker_offline).on_click(cx.listener(move |this, _, window, cx| this.run(Command::RestartSandbox(restart_id.clone()), window, cx))),
            );
        }
        if owns {
            let (fork_id, template_id, delete_id) = (id.clone(), id.clone(), id.clone());
            actions = actions
                .child(button("sb-fork", "Fork").icon(Icon::Fork).disabled(!can_fork(sandbox)).on_click(cx.listener(move |this, _, window, cx| this.run(Command::ForkSandbox(fork_id.clone()), window, cx))))
                .child(button("sb-template", "Save as template").icon(Icon::Template).disabled(!can_fork(sandbox)).on_click(cx.listener(move |this, _, window, cx| this.run(Command::SaveTemplate(template_id.clone()), window, cx))))
                .child(
                    button("sb-delete", "Delete")
                        .icon(Icon::Trash)
                        .danger(true)
                        .disabled(sandbox.state == "deleting" || sandbox.state == "moving")
                        .on_click(cx.listener(move |this, _, window, cx| this.run(Command::DeleteSandbox(delete_id.clone()), window, cx))),
                );
        }
        if shared {
            let leaving = sandbox.clone();
            actions = actions.child(button("sb-leave", "Leave").icon(Icon::Logout).on_click(cx.listener(move |this, _, window, cx| this.leave_sandbox(leaving.clone(), window, cx))));
        }
        let rename_id = id.clone();
        let mut header = div()
            .w_full()
            .max_w(px(1000.))
            .mx_auto()
            .px_8()
            .pt(px(crate::workspace::TOOLBAR_HEIGHT))
            .pb_10()
            .flex()
            .flex_col()
            .gap_5()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_1()
                    .text_size(px(12.5))
                    .text_color(theme.muted)
                    .child(div().id("crumb-sandboxes").cursor_pointer().hover(|s| s.text_color(theme.text)).child("Sandboxes").on_click(cx.listener(|this, _, window, cx| this.run(Command::Sandboxes, window, cx))))
                    .child(ui::icon(Icon::ChevronRight, 13., theme.faint))
                    .child(div().truncate().text_color(theme.text).child(sandbox.name.clone())),
            )
            .child(
                div()
                    .flex()
                    .flex_wrap()
                    .items_start()
                    .gap_4()
                    .child(
                        div()
                            .flex_auto()
                            .min_w(px(260.))
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(
                                div()
                                    .flex()
                                    .items_center()
                                    .gap_2()
                                    .child(div().min_w_0().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(sandbox.name.clone()))
                                    .when(owns, |d| {
                                        d.child(
                                            ui::icon_button("sb-rename", Icon::Pencil, &theme)
                                                .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Rename")).into())
                                                .on_click(cx.listener(move |this, _, window, cx| this.run(Command::RenameSandbox(rename_id.clone()), window, cx))),
                                        )
                                    })
                                    .child(status_pill(sandbox, cx)),
                            ),
                    )
                    .child(actions),
            )
            .child(div().mt(px(-10.)).text_size(px(12.5)).text_color(theme.muted).child(sub));
        if shared {
            let owner = if sandbox.owner.is_empty() { "its owner".to_string() } else { sandbox.owner.clone() };
            let text = if sandbox.access == "use" {
                format!("Shared with you by {owner} · you can use it. You can use its terminal and desktop, run commands, open ports, start and stop it, and work with Claude sessions, which run on {owner}'s Claude subscription. Deleting, renaming, forking and sharing stay with the owner.")
            } else {
                format!("Shared with you by {owner} · you can watch it. You can watch its desktop and Claude sessions, but not type, click, open the terminal or run anything.")
            };
            header = header.child(parts::callout(if sandbox.access == "use" { Icon::Users } else { Icon::Eye }, text, theme.muted, &theme));
        }
        if sandbox.worker_offline {
            let host = offline_host(sandbox);
            let text = if sandbox.state == "stopped" || sandbox.state == "error" {
                format!("{host} is offline and holds this sandbox’s disk, so it cannot start, move or be copied until it reconnects.")
            } else {
                format!("{host} is offline, so this sandbox cannot be reached. It comes back when the machine reconnects.")
            };
            header = header.child(parts::hint(text, &theme));
        }
        if (sandbox.state == "error" || sandbox.state == "stopped") && !sandbox.error.is_empty() {
            header = header.child(div().flex().items_start().gap_2().text_size(px(12.5)).text_color(theme.danger).child(ui::icon(Icon::Alert, 14., theme.danger)).child(div().flex_1().child(sandbox.error.clone())));
        }
        if let Some(notice) = deletion_notice(sandbox) {
            header = header.child(parts::callout(Icon::Alert, format!("{notice} · This server deletes sandboxes that stay stopped too long. Starting it resets the clock."), theme.warning, &theme));
        }
        if sandbox.state == "stopped" && !sandbox.stop_reason.is_empty() && sandbox.error.is_empty() {
            header = header.child(parts::callout(Icon::Clock, format!("{}. Start it to pick up where it left off.", sandbox.stop_reason.trim_end_matches('.')), theme.muted, &theme));
        }
        let tab = self.sandbox_ui.tab;
        let port_count = sandbox.ports().len();
        let view_only = sandbox.access == "view";
        let tabs = div().flex().gap_1().border_b_1().border_color(theme.border).children(TABS.iter().filter(|(t, ..)| !view_only || matches!(t, SandboxTab::Overview | SandboxTab::Desktop)).map(|(t, label, icon)| {
            let t = *t;
            let selected = t == tab;
            div()
                .id(SharedString::from(format!("sb-tab-{label}")))
                .px_2p5()
                .pb_2()
                .pt_1()
                .mb(px(-1.))
                .flex()
                .items_center()
                .gap_1p5()
                .border_b_2()
                .border_color(if selected { theme.text } else { gpui::transparent_black() })
                .text_size(px(13.))
                .font_weight(if selected { FontWeight::MEDIUM } else { FontWeight::NORMAL })
                .text_color(if selected { theme.text } else { theme.muted })
                .cursor_pointer()
                .hover(|s| s.text_color(theme.text))
                .on_click(cx.listener(move |this, _, window, cx| this.select_sandbox_tab(t, window, cx)))
                .child(ui::icon(*icon, 15., if selected { theme.text } else { theme.muted }))
                .child(*label)
                .when(t == SandboxTab::Ports && port_count > 0, |d| d.child(parts::badge(port_count.to_string(), theme.muted, &theme)))
        }));
        header.child(tabs)
    }

    pub fn sandbox_overview_top(&mut self, body: gpui::Div, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let running = reachable(sandbox);
        let stats = self.sandbox_ui.stats.clone().filter(|_| running);
        let usage = self.sandbox_ui.usage.clone();
        let range = self.sandbox_ui.range;
        let charts = stats.is_some() && !usage.is_empty();
        let to = usage.last().map(|s| s.t).unwrap_or(0.);
        let from = to - RANGES[range.min(2)].2;
        let note = if sandbox.worker_offline { "Shown while its machine is online" } else { "Shown while running" };
        let idle = |icon: Icon, label: &'static str, value: String| {
            usage_card(&theme).child(meter_head(icon, label, value.into(), "".into(), &theme)).child(if running {
                div().h(px(56.)).rounded(px(6.)).bg(theme.field).into_any_element()
            } else {
                div().h(px(56.)).flex().items_center().text_size(px(12.)).text_color(theme.faint).child(note).into_any_element()
            })
        };
        let cpu = match &stats {
            Some(stats) if charts => usage_card(&theme)
                .child(meter_head(Icon::Cpu, "CPU", format!("{:.0}%", stats.cpu).into(), format!("of {} vCPU", sandbox.cpus).into(), &theme))
                .child(sparkline(usage.iter().map(|s| (s.t, s.cpu)).collect(), from, to, 100., theme.accent)),
            Some(stats) => usage_card(&theme)
                .child(meter_head(Icon::Cpu, "Load (1 min)", format!("{:.2}", stats.load1).into(), format!("/ {}", sandbox.cpus).into(), &theme))
                .child(bar(stats.load1 / sandbox.cpus.max(1) as f64, &theme)),
            None => idle(Icon::Cpu, "CPU", format!("{} vCPU", sandbox.cpus)),
        };
        let memory = match &stats {
            Some(stats) if charts => usage_card(&theme)
                .child(meter_head(Icon::Memory, "Memory", parts::format_memory(stats.mem_used_mb.round()).into(), format!("of {}", parts::format_memory(parts::planned_or(sandbox.memory_mb, stats.mem_total_mb).round())).into(), &theme))
                .child(sparkline(usage.iter().map(|s| (s.t, s.mem_used_mb)).collect(), from, to, stats.mem_total_mb, theme.accent)),
            Some(stats) => usage_card(&theme)
                .child(meter_head(Icon::Memory, "Memory", parts::format_memory(stats.mem_used_mb.round()).into(), format!("of {}", parts::format_memory(parts::planned_or(sandbox.memory_mb, stats.mem_total_mb).round())).into(), &theme))
                .child(bar(stats.mem_used_mb / stats.mem_total_mb.max(1.), &theme)),
            None => idle(Icon::Memory, "Memory", parts::format_memory(sandbox.memory_mb as f64)),
        };
        let disk = match &stats {
            Some(stats) => usage_card(&theme)
                .child(meter_head(Icon::Disk, "Disk", format!("{:.1} GB", stats.disk_used_gb).into(), format!("of {}", parts::format_disk(parts::planned_or(sandbox.disk_gb, stats.disk_total_gb))).into(), &theme))
                .child(div().h(px(56.)).flex().flex_col().justify_end().child(bar(stats.disk_used_gb / stats.disk_total_gb.max(1.), &theme))),
            None => idle(Icon::Disk, "Disk", parts::format_disk(sandbox.disk_gb as f64)),
        };
        let usage_section = div()
            .flex()
            .flex_col()
            .gap_2p5()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().child(ui::group_title("Usage", cx)))
                    .when(charts, |d| {
                        let entity = cx.entity().downgrade();
                        d.child(parts::segmented("usage-range", &[(0, "1h"), (1, "6h"), (2, "24h")], range, &theme, move |picked, _, cx| {
                            entity
                                .update(cx, |this, cx| {
                                    this.sandbox_ui.range = picked;
                                    cx.notify();
                                })
                                .ok();
                        }))
                    }),
            )
            .child(match (&self.sandbox_ui.stats_error, &stats) {
                (Some(error), None) if running => ui::grouped(&theme).p_4().text_size(px(12.5)).text_color(theme.danger).child(format!("Stats unavailable: {error}")).into_any_element(),
                _ => div().flex().gap_3().child(cpu).child(memory).child(disk).into_any_element(),
            });
        let zone = self.user_zone(cx);
        let mut rows: Vec<(&str, AnyElement)> = Vec::new();
        let text = |value: String| div().text_color(theme.text).child(value).into_any_element();
        rows.push(("ID", ui::mono(sandbox.id.clone()).text_color(theme.text).into_any_element()));
        rows.push(("Status", status_pill(sandbox, cx).into_any_element()));
        rows.push((
            "Size",
            div()
                .flex()
                .child(div().text_color(theme.text).child(crate::routines_page::upper_first(if sandbox.size.is_empty() { "custom" } else { &sandbox.size })))
                .child(div().text_color(theme.muted).child(format!(" · {}", parts::size_summary(sandbox.cpus, sandbox.memory_mb, sandbox.disk_gb))))
                .into_any_element(),
        ));
        rows.push((
            "Worker",
            div()
                .flex()
                .items_center()
                .gap_2()
                .child(div().text_color(theme.text).child(if sandbox.node_name.is_empty() { sandbox.node_id.clone() } else { sandbox.node_name.clone() }))
                .when(!sandbox.group.is_empty() && sandbox.group != "default", |d| d.child(parts::badge(sandbox.group.clone(), theme.muted, &theme)))
                .into_any_element(),
        ));
        if sandbox.access.is_empty() {
            let backup = if sandbox.state == "stopped" && !sandbox.worker_offline {
                let path = format!("{}/backup", api::sandbox_path(&sandbox.id));
                let store = self.store.clone();
                div()
                    .id("sb-backup-tip")
                    .flex()
                    .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Save this sandbox’s whole disk as a file on your computer; ent restore makes a new sandbox from it")).into())
                    .child(button("sb-backup", "Download backup").icon(Icon::Download).small().on_click(move |_, _, cx| store.update(cx, |store, cx| store.open_dashboard(&path, cx))))
                    .into_any_element()
            } else {
                let hint = if sandbox.worker_offline { "Available once its machine is back online" } else { "Stop the sandbox to download its disk as a file" };
                div().text_color(theme.muted).child(hint).into_any_element()
            };
            rows.push(("Backup", backup));
        }
        if !sandbox.owner.is_empty() {
            let owner = sandbox.owner.clone();
            rows.push((
                "Owner",
                div()
                    .id("owner-link")
                    .text_color(theme.link)
                    .cursor_pointer()
                    .child(owner.clone())
                    .on_click(move |_, _, cx| cx.open_url(&format!("https://github.com/{}", api::escape(&owner))))
                    .into_any_element(),
            ));
        }
        rows.push(("IP address", ui::mono(if sandbox.ip.is_empty() { "—".to_string() } else { sandbox.ip.clone() }).text_color(theme.text).into_any_element()));
        rows.push((
            "Repositories",
            if sandbox.repos.is_empty() {
                div().text_color(theme.faint).child("None").into_any_element()
            } else {
                div()
                    .flex()
                    .flex_wrap()
                    .gap_1p5()
                    .children(sandbox.repos.iter().enumerate().map(|(i, repo)| {
                        let url = format!("https://github.com/{repo}");
                        div()
                            .id(("repo-chip", i))
                            .px_2()
                            .h(px(22.))
                            .flex()
                            .items_center()
                            .gap_1()
                            .rounded(px(6.))
                            .bg(theme.field)
                            .text_size(px(12.))
                            .text_color(theme.text)
                            .cursor_pointer()
                            .hover(|s| s.bg(theme.selected))
                            .on_click(move |_, _, cx| cx.open_url(&url))
                            .child(ui::icon(Icon::Github, 11., theme.muted))
                            .child(repo.clone())
                    }))
                    .into_any_element()
            },
        ));
        let forked = sandbox.forked_from.clone();
        rows.push((
            "Created",
            div()
                .flex()
                .flex_col()
                .child(text(parts::format_date(&sandbox.created_at, &zone)))
                .when_some(forked, |d, origin| {
                    let target = self.store.read(cx).sandboxes.iter().find(|s| s.id == origin.id || s.name == origin.name).map(|s| s.id.clone());
                    d.child(
                        div()
                            .flex()
                            .text_size(px(12.))
                            .text_color(theme.muted)
                            .child("Forked from\u{a0}")
                            .child(if origin.deleted || target.is_none() {
                                div().child(if origin.deleted { format!("{} (deleted)", origin.name) } else { origin.name.clone() }).into_any_element()
                            } else {
                                let target = target.clone().unwrap_or_default();
                                div().id("fork-origin").text_color(theme.link).cursor_pointer().child(origin.name.clone()).on_click(cx.listener(move |this, _, window, cx| this.run(Command::OpenSandbox(target.clone()), window, cx))).into_any_element()
                            }),
                    )
                })
                .into_any_element(),
        ));
        let started = if running { sandbox.started_at.as_deref().map(|s| parts::format_date(s, &zone)).unwrap_or_else(|| "—".into()) } else { "—".into() };
        let uptime = if running { sandbox.started_at.as_deref().and_then(parts::since).or_else(|| stats.as_ref().map(|s| parts::format_duration(s.uptime))) } else { None };
        rows.push(("Started", div().flex().child(text(started)).when_some(uptime, |d, up| d.child(div().text_color(theme.muted).child(format!(" · up {up}")))).into_any_element()));
        rows.push(("Auto-stop", div().flex().child(text(auto_stop_summary(sandbox))).when_some(idle_note(sandbox), |d, note| d.child(div().text_color(theme.muted).child(format!(" · {note}")))).into_any_element()));
        if let Some(stats) = &stats {
            rows.push(("Load", div().flex().child(text(format!("{:.2}", stats.load1))).child(div().text_color(theme.muted).child(format!(" on {} vCPU", sandbox.cpus))).into_any_element()));
            rows.push(("Desktop", text(if stats.desktop { "Running".into() } else { "Not running".into() })));
        }
        let mut details = ui::grouped(&theme).child(parts::card_header("Details", None, &theme));
        let mut grid = div().px_4().py_2().flex().flex_col();
        for (i, (label, value)) in rows.into_iter().enumerate() {
            grid = grid.child(
                div()
                    .py_1p5()
                    .flex()
                    .items_start()
                    .gap_4()
                    .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                    .text_size(px(13.))
                    .child(div().w(px(120.)).flex_none().text_color(theme.muted).child(label))
                    .child(div().flex_1().min_w_0().child(value)),
            );
        }
        details = details.child(grid);
        body.child(usage_section).child(details)
    }

    pub fn sandbox_overview_rest(&mut self, mut body: gpui::Div, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let owns = sandbox.access.is_empty();
        if !sandbox.template.is_empty() {
            body = body.child(self.template_origin(sandbox, cx));
        }
        if owns {
            body = body.child(self.tools_card(sandbox, cx)).child(self.auto_stop_card(sandbox, cx)).child(self.admin_card(sandbox, cx));
        }
        if sandbox.access != "view" {
            body = body.child(self.connect_card(sandbox, cx));
        }
        let _ = theme;
        body
    }

    pub fn user_zone(&self, cx: &gpui::App) -> String {
        parts::zone_name(self.store.read(cx).me.as_ref().map(|m| m.timezone.as_str()).unwrap_or_default())
    }

    fn template_origin(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let setup = sandbox.setup.clone();
        let version = if sandbox.template_version > 0 { format!("v{}", sandbox.template_version) } else { "—".into() };
        let status = setup.as_ref().map(|s| {
            let (label, color) = match s.state.as_str() {
                "pending" => ("Waiting for first boot", theme.faint),
                "running" => ("Running", theme.warning),
                "done" => ("Done", theme.success),
                "failed" => ("Failed", theme.danger),
                other => (other, theme.faint),
            };
            ui::chip(label.to_string(), color).into_any_element()
        });
        let title = div()
            .flex()
            .items_center()
            .gap_1p5()
            .child(ui::icon(Icon::Template, 15., theme.muted))
            .child("From template")
            .child(div().id("template-link").font_family(crate::theme::MONO_FONT).text_color(theme.link).cursor_pointer().child(sandbox.template.clone()).on_click(cx.listener(|this, _, window, cx| this.run(Command::Templates, window, cx))))
            .child(div().text_color(theme.muted).font_weight(FontWeight::NORMAL).child(version));
        let mut card = ui::grouped(&theme).child(div().px_4().py_3().flex().items_center().gap_3().border_b_1().border_color(theme.border).child(div().flex_1().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title)).children(status));
        let mut inner = div().p_4().flex().flex_col().gap_3();
        match setup {
            Some(setup) => {
                let log: String = {
                    let trimmed = setup.log.trim_end();
                    let lines: Vec<&str> = trimmed.lines().collect();
                    lines[lines.len().saturating_sub(80)..].join("\n")
                };
                inner = inner.child(
                    div()
                        .flex()
                        .flex_col()
                        .gap_1p5()
                        .child(parts::label("Setup command", &theme))
                        .child(div().rounded(px(8.)).bg(theme.code_bg).p_3().font_family(crate::theme::MONO_FONT).text_size(px(12.)).text_color(theme.text).child(setup.command.clone()))
                        .child(parts::hint("Runs once as user user in the home folder after the first boot.", &theme)),
                );
                if !log.is_empty() {
                    let open = setup.state == "failed" || self.sandbox_ui.setup_log_open;
                    if setup.state != "failed" {
                        inner = inner.child(
                            div()
                                .id("setup-log-toggle")
                                .flex()
                                .items_center()
                                .gap_1()
                                .text_size(px(12.5))
                                .text_color(theme.muted)
                                .cursor_pointer()
                                .child(ui::icon(if open { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.muted))
                                .child("Show output")
                                .on_click(cx.listener(|this, _, _, cx| {
                                    this.sandbox_ui.setup_log_open = !this.sandbox_ui.setup_log_open;
                                    cx.notify();
                                })),
                        );
                    } else {
                        inner = inner.child(parts::label("Output", &theme));
                    }
                    if open {
                        inner = inner.child(div().rounded(px(8.)).bg(theme.code_bg).p_3().font_family(crate::theme::MONO_FONT).text_size(px(11.5)).line_height(px(16.)).text_color(theme.text).child(log));
                    }
                }
            }
            None => inner = inner.child(div().text_size(px(13.)).text_color(theme.muted).child("The template has no setup command, so this sandbox started exactly as the template was saved.")),
        }
        card = card.child(inner);
        card
    }

    fn tools_card(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let tools = sandbox.tools.clone().unwrap_or_default();
        let mut list = div().p_4().flex().flex_col().gap_4();
        for (i, (key, name, icon, description)) in TOOLS.iter().enumerate() {
            let enabled = tools.get(*key).copied().unwrap_or(true);
            let busy = self.sandbox_ui.tool_busy.contains(*key);
            let id = sandbox.id.clone();
            list = list.child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(div().size(px(34.)).flex_none().rounded(px(8.)).bg(theme.field).flex().items_center().justify_center().child(ui::icon(*icon, 18., theme.muted)))
                    .child(div().flex_1().min_w_0().flex().flex_col().gap_0p5().child(div().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(*name)).child(parts::hint(*description, &theme)))
                    .child(parts::switch(("tool-switch", i), enabled, busy, &theme).on_click(cx.listener(move |this, _, _, cx| {
                        if this.sandbox_ui.tool_busy.contains(*key) {
                            return;
                        }
                        this.sandbox_ui.tool_busy.insert(key.to_string());
                        let next = !enabled;
                        let mut tools = serde_json::Map::new();
                        tools.insert(key.to_string(), json!(next));
                        this.patch_sandbox(
                            id.clone(),
                            json!({ "tools": tools }),
                            move |this, result, cx| {
                                this.sandbox_ui.tool_busy.remove(*key);
                                this.store.update(cx, |store, cx| match result {
                                    Ok(_) => store.toast(format!("{name} turned {}", if next { "on" } else { "off" }), Some("New Claude Code sessions in this sandbox pick it up.".into()), false, cx),
                                    Err(error) => store.toast(format!("Could not turn {name} {}", if next { "on" } else { "off" }), Some(error), true, cx),
                                });
                            },
                            cx,
                        );
                        cx.notify();
                    }))),
            );
        }
        ui::grouped(&theme).child(parts::card_header("Tools", Some(div().text_size(px(12.)).text_color(theme.muted).child("What Claude Code gets in this sandbox").into_any_element()), &theme)).child(list)
    }

    fn auto_stop_card(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let own = sandbox.auto_stop.clone();
        let current = if own.is_empty() { default_auto_stop_label(sandbox) } else { auto_stop_label(&own) };
        let open = self.sandbox_ui.auto_stop_open;
        let busy = self.sandbox_ui.auto_stop_busy;
        let summary = idle_note(sandbox).unwrap_or_else(|| auto_stop_summary(sandbox));
        let mut options: Vec<(String, String)> = vec![(default_auto_stop_label(sandbox), "default".into())];
        options.extend(auto_stop_options(&own));
        let picker = div()
            .id("auto-stop-select")
            .flex_none()
            .h(px(30.))
            .px_3()
            .flex()
            .items_center()
            .gap_2()
            .rounded(px(8.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.control)
            .text_size(px(13.))
            .text_color(theme.text)
            .when(busy, |d| d.opacity(0.5))
            .when(!busy, |d| d.cursor_pointer().hover(|s| s.bg(theme.hover)))
            .child(current)
            .child(ui::icon(Icon::ChevronDown, 12., theme.muted))
            .on_click(cx.listener(|this, _, _, cx| {
                if !this.sandbox_ui.auto_stop_busy {
                    this.sandbox_ui.auto_stop_open = !this.sandbox_ui.auto_stop_open;
                    cx.notify();
                }
            }));
        let menu = open.then(|| {
            let id = sandbox.id.clone();
            div()
                .flex()
                .flex_wrap()
                .gap_1p5()
                .children(options.into_iter().enumerate().map(move |(i, (label, value))| {
                    let selected = if own.is_empty() { value == "default" } else { value == own };
                    let id = id.clone();
                    div()
                        .id(("auto-stop-option", i))
                        .px_2p5()
                        .h(px(26.))
                        .flex()
                        .items_center()
                        .rounded(px(7.))
                        .text_size(px(12.5))
                        .bg(if selected { theme.accent } else { theme.field })
                        .text_color(if selected { theme.accent_text } else { theme.text })
                        .cursor_pointer()
                        .when(!selected, |d| d.hover(|s| s.bg(theme.selected)))
                        .child(label)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.sandbox_ui.auto_stop_open = false;
                            this.sandbox_ui.auto_stop_busy = true;
                            this.patch_sandbox(
                                id.clone(),
                                json!({ "autoStop": value }),
                                |this, result, cx| {
                                    this.sandbox_ui.auto_stop_busy = false;
                                    this.store.update(cx, |store, cx| match result {
                                        Ok(sandbox) => store.toast("Auto-stop saved", Some(auto_stop_summary(&sandbox)), false, cx),
                                        Err(error) => store.toast("Could not save auto-stop", Some(error), true, cx),
                                    });
                                },
                                cx,
                            );
                            cx.notify();
                        }))
                }))
        });
        ui::grouped(&theme)
            .child(parts::card_header(
                "Auto-stop",
                Some(if busy { crate::sessions_page::spinner("auto-stop-saving", 13., theme.muted) } else { div().text_size(px(12.)).text_color(theme.muted).child(summary).into_any_element() }),
                &theme,
            ))
            .child(
                div()
                    .p_4()
                    .flex()
                    .flex_col()
                    .gap_3()
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_3()
                            .child(div().size(px(34.)).flex_none().rounded(px(8.)).bg(theme.field).flex().items_center().justify_center().child(ui::icon(Icon::Clock, 18., theme.muted)))
                            .child(div().flex_1().min_w_0().child(parts::hint("Stops this sandbox cleanly once nothing has used it for this long: no Claude session working or waiting on a timer, no typing in a terminal or input on the desktop, no API calls, preview traffic or routine runs, and CPU under 10%. Its disk is kept.", &theme)))
                            .child(picker),
                    )
                    .children(menu),
            )
    }

    fn admin_card(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let enabled = sandbox.admin;
        let busy = self.sandbox_ui.admin_busy;
        let id = sandbox.id.clone();
        ui::grouped(&theme).child(
            div()
                .p_4()
                .flex()
                .items_center()
                .gap_3()
                .child(div().size(px(34.)).flex_none().rounded(px(8.)).bg(theme.field).flex().items_center().justify_center().child(ui::icon(Icon::Key, 18., theme.muted)))
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .flex_col()
                        .gap_0p5()
                        .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Admin sandbox"))
                        .child(parts::hint("Gives this sandbox full access to its owner’s account instead of only the sandboxes it created. Claude Code inside can sign in to the dashboard as that person, change their settings and manage all of their sandboxes. Only turn this on for a sandbox you trust.", &theme)),
                )
                .child(parts::switch("admin-switch", enabled, busy, &theme).on_click(cx.listener(move |this, _, _, cx| {
                    if this.sandbox_ui.admin_busy {
                        return;
                    }
                    this.sandbox_ui.admin_busy = true;
                    let next = !enabled;
                    this.patch_sandbox(
                        id.clone(),
                        json!({ "admin": next }),
                        move |this, result, cx| {
                            this.sandbox_ui.admin_busy = false;
                            this.store.update(cx, |store, cx| match result {
                                Ok(_) => store.toast(if next { "Admin sandbox turned on" } else { "Admin sandbox turned off" }, Some("The sandbox is being updated.".into()), false, cx),
                                Err(error) => store.toast("Could not change the admin sandbox", Some(error), true, cx),
                            });
                        },
                        cx,
                    );
                    cx.notify();
                }))),
        )
    }

    fn connect_card(&mut self, sandbox: &Sandbox, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let windows = self.sandbox_ui.windows_cli.unwrap_or(cfg!(target_os = "windows"));
        let origin = self.store.read(cx).server.trim_end_matches('/').to_string();
        let install = if windows { format!("irm {origin}/install-cli.ps1 | iex") } else { format!("curl -fsSL {origin}/install-cli.sh | sh") };
        let copied = self.sandbox_ui.copied.clone().unwrap_or_default();
        let name = sandbox.name.clone();
        let snippets = [
            ("Shell", format!("ent ssh {name}")),
            ("Claude Code", format!("ent use {name}\nent claude")),
            ("Start a session", format!("ent sessions start -s {name} \"fix the failing tests\"")),
            ("Run a command", format!("ent exec {name} -- git status")),
            ("Desktop", format!("ent desktop {name}")),
            ("Forward a port to localhost", format!("ent forward {name} 3000")),
        ];
        let entity = cx.entity().downgrade();
        let install_block = div()
            .flex()
            .flex_col()
            .gap_2()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().flex().items_center().gap_1p5().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(ui::icon(Icon::Download, 14., theme.muted)).child("Install the ent CLI"))
                    .child(parts::segmented("cli-os", &[(false, "macOS / Linux"), (true, "Windows")], windows, &theme, move |picked, _, cx| {
                        entity
                            .update(cx, |this, cx| {
                                this.sandbox_ui.windows_cli = Some(picked);
                                cx.notify();
                            })
                            .ok();
                    })),
            )
            .child(parts::hint(format!("Paste this into {} on your computer:", if windows { "PowerShell" } else { "Terminal" }), &theme))
            .child(self.copy_block("cli-install", install, &copied, cx))
            .child(parts::hint("It signs you in with GitHub and sets up Claude. Then the commands below work from any terminal.", &theme));
        let mut grid = div().p_4().flex().flex_col().gap_4().child(install_block);
        let mut row = div().flex().gap_4();
        for (i, (label, code)) in snippets.into_iter().enumerate() {
            row = row.child(div().flex_1().min_w_0().flex().flex_col().gap_1p5().child(parts::label(label, &theme)).child(self.copy_block(SharedString::from(format!("cli-snippet-{i}")), code, &copied, cx)));
            if i % 2 == 1 {
                grid = grid.child(row);
                row = div().flex().gap_4();
            }
        }
        ui::grouped(&theme)
            .child(parts::card_header(
                "Connect from your machine",
                Some(button("cli-docs", "CLI docs").icon(Icon::Book).small().ghost().on_click(|_, _, cx| cx.open_url("https://github.com/Askrike/ent#cli")).into_any_element()),
                &theme,
            ))
            .child(grid)
    }

    pub fn copy_block(&mut self, key: impl Into<SharedString>, code: String, copied: &str, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let key: SharedString = key.into();
        let flag = key.to_string();
        let shown = copied == key.as_ref();
        let text = code.clone();
        parts::code_block(key, code, shown, &theme)
            .cursor_pointer()
            .on_click(cx.listener(move |this, _, _, cx| {
                cx.write_to_clipboard(gpui::ClipboardItem::new_string(text.clone()));
                this.flash_copied(flag.clone(), cx)
            }))
            .into_any_element()
    }
}
