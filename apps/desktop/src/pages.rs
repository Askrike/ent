use gpui::{AnyElement, App, Context, FontWeight, Window, div, prelude::*, px};

use crate::api;
use crate::palette::Command;
use crate::new_sandbox::{Need, capitalize, format_memory, has_quota, owned_usage};
use crate::time::parse_rfc3339;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

fn section(title: &'static str, body: impl IntoElement, cx: &App) -> gpui::Div {
    div().flex().flex_col().gap_2p5().child(ui::group_title(title, cx)).child(body)
}

pub(crate) fn page(id: &'static str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div().id(id).size_full().overflow_y_scroll().bg(theme.page)
}

pub(crate) fn column() -> gpui::Div {
    div().w_full().max_w(px(780.)).mx_auto().px_8().pt(px(crate::workspace::TOOLBAR_HEIGHT)).pb_10().flex().flex_col().gap_7()
}

pub(crate) fn heading(title: &str, subtitle: String, action: Option<AnyElement>, theme: &Theme) -> gpui::Div {
    div()
        .flex()
        .items_end()
        .gap_3()
        .child(
            div()
                .flex_1()
                .min_w_0()
                .flex()
                .flex_col()
                .gap_1()
                .child(div().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(title.to_string()))
                .when(!subtitle.is_empty(), |d| d.child(div().text_size(px(13.)).line_height(px(19.)).text_color(theme.muted).child(subtitle))),
        )
        .children(action)
}

fn row(i: usize, theme: &Theme) -> gpui::Div {
    div().px_4().py_2p5().flex().items_center().gap_3().when(i > 0, |d| d.border_t_1().border_color(theme.border))
}

fn gb(mb: u32) -> String {
    let gb = mb as f64 / 1024.;
    if gb.fract() == 0. { format!("{gb:.0} GB") } else { format!("{gb:.1} GB") }
}

impl Workspace {
    pub fn render_sandboxes(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let mut sandboxes = store.sandboxes.clone();
        sandboxes.sort_by_cached_key(|s| std::cmp::Reverse(parse_rfc3339(&s.created_at).unwrap_or_default()));
        let mut shared = store.shared_sandboxes.clone();
        shared.sort_by_cached_key(|s| std::cmp::Reverse(parse_rfc3339(&s.created_at).unwrap_or_default()));
        let me = store.me.clone();
        let admin = me.as_ref().is_none_or(|me| me.admin);
        let loaded = store.loaded;
        let integrations = store.integrations.clone();
        let new_button = button("sandboxes-new", "New sandbox")
            .icon(Icon::Plus)
            .primary()
            .shortcut("secondary-shift-n")
            .on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSandbox, window, cx)))
            .into_any_element();
        let mut body = column().child(heading("Sandboxes", fleet_summary(&sandboxes), Some(new_button), &theme));
        if let Some(me) = me.as_ref().filter(|me| !me.admin && has_quota(me)) {
            body = body.child(quota_card(me, &owned_usage(me, &sandboxes), &theme));
        }
        if let Some(integrations) = integrations.filter(|_| loaded) {
            let steps = [
                Step {
                    done: integrations.github.installed,
                    title: "Connect GitHub",
                    text: if admin { "One click creates a GitHub App so sandboxes can clone and push." } else { "Install the ent GitHub App on your account so sandboxes can clone and push." },
                    action: "Connect",
                    path: "/settings#github",
                },
                Step { done: integrations.claude.configured, title: "Sign in to Claude", text: "Sign in with Claude once and every sandbox starts signed in.", action: "Sign in", path: "/settings#claude" },
            ];
            if steps.iter().any(|step| !step.done) {
                body = body.child(self.checklist(&steps, cx));
            }
        }
        if sandboxes.is_empty() {
            body = body.child(if loaded {
                ui::grouped(&theme)
                    .p_8()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_3()
                    .child(ui::icon(Icon::Sandbox, 24., theme.faint))
                    .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("No sandboxes yet"))
                    .child(
                        div()
                            .max_w(px(460.))
                            .text_center()
                            .text_size(px(13.))
                            .line_height(px(19.))
                            .text_color(theme.muted)
                            .child("Spin up a sandbox here, or from your terminal. Each sandbox is a full Linux system with Claude Code, git and a desktop."),
                    )
                    .child(button("sandboxes-empty-new", "New sandbox").icon(Icon::Plus).primary().on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSandbox, window, cx))))
                    .into_any_element()
            } else {
                ui::grouped(&theme).p_5().text_size(px(13.)).text_color(theme.faint).child("Loading…").into_any_element()
            });
        } else {
            let mut list = ui::grouped(&theme);
            for (i, sandbox) in sandboxes.iter().enumerate() {
                list = list.child(self.sandbox_list_row(sandbox, i, i, admin, cx));
            }
            body = body.child(list);
        }
        if !shared.is_empty() {
            let mut list = ui::grouped(&theme);
            for (i, sandbox) in shared.iter().enumerate() {
                list = list.child(self.sandbox_list_row(sandbox, sandboxes.len() + i, i, admin, cx));
            }
            body = body.child(section("Shared with you", list, cx));
        }
        page("sandboxes", &theme).child(body)
    }

    fn checklist(&self, steps: &[Step], cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let done = steps.iter().filter(|s| s.done).count();
        let mut grid = div().flex().gap_3();
        for (i, step) in steps.iter().enumerate() {
            let store = self.store.clone();
            let path = step.path;
            grid = grid.child(
                div()
                    .flex_1()
                    .min_w_0()
                    .p_3()
                    .rounded(px(10.))
                    .bg(theme.field)
                    .flex()
                    .flex_col()
                    .gap_1p5()
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(ui::icon(if step.done { Icon::Check } else { Icon::Help }, 14., if step.done { theme.success } else { theme.faint }))
                            .child(div().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(if step.done { theme.muted } else { theme.text }).child(step.title)),
                    )
                    .child(div().text_size(px(12.)).line_height(px(17.)).text_color(theme.muted).child(step.text))
                    .when(!step.done, |d| {
                        d.child(div().child(button(("checklist", i), step.action).small().on_click(move |_, _, cx| store.update(cx, |store, cx| store.open_dashboard(path, cx)))))
                    }),
            );
        }
        ui::grouped(&theme)
            .p_4()
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_3()
                    .child(
                        div()
                            .flex_1()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Get set up"))
                            .child(div().text_size(px(12.5)).text_color(theme.muted).child("A few one-time steps, then Claude is ready to work in your sandboxes.")),
                    )
                    .child(div().text_size(px(12.)).text_color(theme.faint).child(format!("{done} of {} done", steps.len()))),
            )
            .child(grid)
    }

    fn sandbox_list_row(&self, sandbox: &api::Sandbox, i: usize, position: usize, admin: bool, cx: &mut Context<Self>) -> gpui::Stateful<gpui::Div> {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let reachable = sandbox.running() && !sandbox.worker_offline;
        let busy = store.busy.contains(&sandbox.id);
        let can_use = sandbox.access != "view";
        let stats = store.stats.get(&sandbox.id).filter(|_| reachable).cloned();
        let usage = store.usage.get(&sandbox.id).filter(|_| reachable).cloned().unwrap_or_default();
        let offline = sandbox.worker_offline && sandbox.state != "stopped" && sandbox.state != "error";
        let state_color = if offline { theme.warning } else { ui::sandbox_state_color(&sandbox.state, cx) };
        let pill = if offline {
            Some("Worker offline".to_string())
        } else if sandbox.state != "running" {
            Some(capitalize(&sandbox.state))
        } else {
            None
        };
        let note = if sandbox.state == "error" && !sandbox.error.is_empty() {
            Some((sandbox.error.clone(), theme.danger))
        } else {
            deletion_notice(sandbox).map(|n| (n, theme.warning))
        };
        let origin = if !sandbox.repos.is_empty() {
            sandbox.repos.join(", ")
        } else if !sandbox.template.is_empty() {
            format!("from {}", sandbox.template)
        } else {
            String::new()
        };
        let mut meta = vec![
            capitalize(if sandbox.size.is_empty() { "custom" } else { &sandbox.size }),
            format!("{} vCPU · {} · {} GB", sandbox.cpus, format_memory(sandbox.memory_mb as f64), sandbox.disk_gb),
        ];
        if let Some(started) = sandbox.started_at.as_deref().filter(|_| reachable).and_then(parse_rfc3339) {
            meta.push(format!("up {}", format_duration(crate::time::now() - started)));
        }
        if admin && !sandbox.node_name.is_empty() {
            meta.push(sandbox.node_name.clone());
        }
        if !origin.is_empty() {
            meta.push(origin);
        }
        let ports = sandbox.ports().to_vec();
        let route = Route::Sandbox(sandbox.id.clone());
        let (terminal_id, desktop_id, delete_id, power_id) = (sandbox.id.clone(), sandbox.id.clone(), sandbox.id.clone(), sandbox.id.clone());
        let deletable = sandbox.state != "deleting" && sandbox.state != "moving";
        let delete_tip: &'static str = if sandbox.state == "moving" { "It can be deleted once it has moved" } else { "Delete" };
        let can_start = sandbox.state == "stopped" || sandbox.state == "error";
        let can_stop = sandbox.state == "running" || sandbox.state == "starting";
        let shared_label = format!("{} · {}", if sandbox.owner.is_empty() { "shared" } else { &sandbox.owner }, if sandbox.access == "use" { "can use" } else { "can view" });
        row(position, &theme)
            .id(("sandbox-list-row", i))
            .cursor_pointer()
            .hover(|s| s.bg(theme.hover))
            .on_click(cx.listener(move |this, _, window, cx| this.navigate_public(route.clone(), window, cx)))
            .child(ui::dot(state_color))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(div().min_w_0().truncate().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(sandbox.name.clone()))
                            .when_some(pill, |d, pill| d.child(ui::chip(pill, state_color)))
                            .when(!sandbox.access.is_empty(), |d| {
                                d.child(
                                    div()
                                        .flex_none()
                                        .px_1p5()
                                        .py_0p5()
                                        .rounded(px(5.))
                                        .bg(theme.field)
                                        .flex()
                                        .items_center()
                                        .gap_1()
                                        .text_size(px(11.))
                                        .text_color(theme.muted)
                                        .child(ui::icon(Icon::Users, 11., theme.muted))
                                        .child(shared_label),
                                )
                            }),
                    )
                    .child(match note {
                        Some((note, color)) => div().text_size(px(12.)).text_color(color).truncate().child(note),
                        None => div().text_size(px(12.)).text_color(theme.faint).truncate().child(meta.join(" · ")),
                    }),
            )
            .when_some(stats, |d, stats| {
                d.child(
                    div()
                        .flex_none()
                        .flex()
                        .items_center()
                        .gap_2()
                        .when(usage.len() > 1, |d| d.child(sparkline(&usage, &theme)))
                        .child(
                            div()
                                .flex()
                                .flex_col()
                                .items_end()
                                .text_size(px(11.5))
                                .text_color(theme.muted)
                                .child(format!("CPU {:.0}%", stats.cpu))
                                .child(format!("{} of {}", format_memory(stats.mem_used_mb.round()), format_memory(stats.mem_total_mb.round()))),
                        ),
                )
            })
            .when(!ports.is_empty(), |d| {
                let mut chips = div().flex_none().flex().gap_1();
                for port in ports.iter().take(2) {
                    chips = chips.child(
                        div()
                            .px_1p5()
                            .py_0p5()
                            .rounded(px(5.))
                            .bg(theme.field)
                            .flex()
                            .items_center()
                            .gap_1()
                            .text_size(px(11.))
                            .text_color(theme.muted)
                            .child(ui::icon(if port.public { Icon::Globe } else { Icon::Lock }, 11., theme.faint))
                            .child(port.port.to_string()),
                    );
                }
                if ports.len() > 2 {
                    chips = chips.child(div().px_1p5().py_0p5().rounded(px(5.)).bg(theme.field).text_size(px(11.)).text_color(theme.muted).child(format!("+{}", ports.len() - 2)));
                }
                d.child(chips)
            })
            .child(
                div()
                    .flex_none()
                    .flex()
                    .items_center()
                    .gap_0p5()
                    .when(can_use, |d| {
                        d.child(
                            ui::icon_button(("list-terminal", i), Icon::Terminal, &theme)
                                .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Open terminal")).into())
                                .on_click(cx.listener(move |this, _, window, cx| {
                                    cx.stop_propagation();
                                    this.run(Command::OpenTerminal(terminal_id.clone()), window, cx)
                                })),
                        )
                    })
                    .child(
                        ui::icon_button(("list-desktop", i), Icon::Monitor, &theme)
                            .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Open desktop")).into())
                            .on_click(cx.listener(move |this, _, window, cx| {
                                cx.stop_propagation();
                                this.run(Command::OpenDesktop(desktop_id.clone()), window, cx)
                            })),
                    )
                    .when(sandbox.access.is_empty(), |d| {
                        d.child(
                            ui::icon_button(("list-delete", i), Icon::Trash, &theme)
                                .tooltip(move |_, cx| cx.new(|_| crate::workspace::Tip(delete_tip)).into())
                                .when(!deletable, |d| d.opacity(0.4))
                                .on_click(cx.listener(move |this, _, window, cx| {
                                    cx.stop_propagation();
                                    if deletable {
                                        this.run(Command::DeleteSandbox(delete_id.clone()), window, cx)
                                    }
                                })),
                        )
                    })
                    .when(can_use, |d| {
                        d.child(div().ml_1().child(if can_start {
                            button(("list-start", i), "Start")
                                .small()
                                .disabled(busy || sandbox.worker_offline)
                                .on_click(cx.listener(move |this, _, window, cx| {
                                    cx.stop_propagation();
                                    this.run(Command::StartSandbox(power_id.clone()), window, cx)
                                }))
                                .into_any_element()
                        } else {
                            button(("list-stop", i), "Stop")
                                .small()
                                .ghost()
                                .disabled(busy || !can_stop || sandbox.worker_offline)
                                .on_click(cx.listener(move |this, _, window, cx| {
                                    cx.stop_propagation();
                                    this.run(Command::StopSandbox(power_id.clone()), window, cx)
                                }))
                                .into_any_element()
                        }))
                    }),
            )
    }

    pub fn render_templates(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let mut templates = store.templates.clone();
        templates.sort_by_key(|t| t.name.to_lowercase());
        let mut list = ui::grouped(&theme);
        if templates.is_empty() {
            list = list.child(
                div()
                    .p_5()
                    .text_size(px(13.))
                    .line_height(px(19.))
                    .text_color(theme.faint)
                    .child(if store.templates_loaded { "No templates yet. Open a sandbox you have set up and choose Save as template." } else { "Loading…" }),
            );
        }
        for (i, template) in templates.iter().enumerate() {
            let ready = template.state == "ready";
            let detail = format!(
                "v{} · {} · {} CPU · {}{}",
                template.version,
                if template.size.is_empty() { "custom" } else { &template.size },
                template.cpus,
                gb(template.memory_mb),
                if template.source_name.is_empty() { String::new() } else { format!(" · from {}", template.source_name) }
            );
            let name = template.name.clone();
            list = list.child(
                row(i, &theme)
                    .child(ui::icon(Icon::Template, 15., theme.muted))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(template.name.clone()))
                            .child(div().text_size(px(12.)).text_color(theme.faint).truncate().child(detail))
                            .when(!template.setup.is_empty(), |d| d.child(ui::mono(template.setup.clone()).text_size(px(11.5)).text_color(theme.faint).truncate()))
                            .when(!template.error.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.danger).child(template.error.clone()))),
                    )
                    .when(!ready, |d| d.child(ui::chip(template.state.clone(), if template.state == "failed" { theme.danger } else { theme.link })))
                    .child(
                        button(("template-new", i), "New sandbox")
                            .icon(Icon::Plus)
                            .small()
                            .disabled(!ready)
                            .on_click(cx.listener(move |this, _, window, cx| this.run(Command::NewFromTemplate(name.clone()), window, cx))),
                    ),
            );
        }
        page("templates", &theme).child(
            column()
                .child(heading("Templates", "Prepared sandboxes to start new ones from in seconds, disk and all.".into(), None, &theme))
                .child(list),
        )
    }

    pub fn render_settings(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        if self.settings_page.is_none() {
            let workspace = cx.entity().downgrade();
            let store = self.store.clone();
            self.settings_page = Some(cx.new(|cx| crate::settings_page::SettingsPage::new(workspace, store, window, cx)));
        }
        self.settings_page.clone().expect("settings page")
    }
}

struct Step {
    done: bool,
    title: &'static str,
    text: &'static str,
    action: &'static str,
    path: &'static str,
}

fn fleet_summary(sandboxes: &[api::Sandbox]) -> String {
    if sandboxes.is_empty() {
        return "Persistent Linux sandboxes for your coding agents.".into();
    }
    let running: Vec<&api::Sandbox> = sandboxes.iter().filter(|s| s.state == "running").collect();
    let counts = format!("{} of {} running", running.len(), sandboxes.len());
    if running.is_empty() {
        return counts;
    }
    let cpus: u32 = running.iter().map(|s| s.cpus).sum();
    let memory: u32 = running.iter().map(|s| s.memory_mb).sum();
    format!("{counts} · {cpus} vCPU and {} memory in use", format_memory(memory as f64))
}

fn format_duration(seconds: i64) -> String {
    if seconds < 60 {
        return format!("{}s", seconds.max(0));
    }
    let minutes = seconds / 60;
    if minutes < 60 {
        return format!("{minutes}m");
    }
    let hours = minutes / 60;
    if hours < 24 {
        return format!("{hours}h {}m", minutes % 60);
    }
    format!("{}d {}h", hours / 24, hours % 24)
}

fn deletion_notice(sandbox: &api::Sandbox) -> Option<String> {
    if sandbox.state != "stopped" || !sandbox.delete_warning {
        return None;
    }
    let day = crate::time::day_label(sandbox.delete_at.as_deref()?)?;
    Some(format!("Deleted on {day} unless started"))
}

fn sparkline(samples: &[api::UsageSample], theme: &Theme) -> impl IntoElement {
    const BARS: usize = 30;
    const HEIGHT: f32 = 20.;
    let to = crate::time::now() as f64;
    let from = to - crate::store::USAGE_SECONDS;
    let mut peaks = [None::<f64>; BARS];
    for sample in samples.iter().filter(|s| s.t >= from) {
        let bucket = (((sample.t - from) / crate::store::USAGE_SECONDS) * BARS as f64).floor().clamp(0., (BARS - 1) as f64) as usize;
        peaks[bucket] = Some(peaks[bucket].map_or(sample.cpu, |p: f64| p.max(sample.cpu)));
    }
    div()
        .w(px(BARS as f32 * 3.))
        .h(px(HEIGHT))
        .flex()
        .items_end()
        .gap(px(1.))
        .children(peaks.into_iter().map(|peak| {
            let height = peak.map(|p| ((p / 100.).clamp(0., 1.) as f32 * HEIGHT).max(1.)).unwrap_or(0.);
            div().w(px(2.)).h(px(height)).rounded_t(px(1.)).bg(theme.link.opacity(0.7))
        }))
}

fn usage_text(used: f64, limit: u32, format: &dyn Fn(f64) -> String, unit: Option<&str>) -> String {
    if limit == 0 {
        return format!("{} · no limit", format(used));
    }
    let used_text = if used == 0. { "0".to_string() } else { unit.map_or_else(|| format(used), |unit| format(used).trim_end_matches(unit).to_string()) };
    format!("{used_text} / {}", format(limit as f64))
}

fn quota_card(me: &api::Me, usage: &Need, theme: &Theme) -> gpui::Div {
    let vcpu = |v: f64| format!("{v} vCPU");
    let memory = |v: f64| format_memory(v);
    let disk = |v: f64| format!("{v} GB");
    let share = |used: f64, limit: u32| if limit > 0 { used / limit as f64 } else { 0. };
    ui::grouped(theme)
        .p_4()
        .flex()
        .flex_col()
        .gap_2()
        .child(usage_bar("vCPU".into(), share(usage.cpus, me.quota.cpus), usage_text(usage.cpus, me.quota.cpus, &vcpu, Some(" vCPU")), theme))
        .child(usage_bar("Memory".into(), share(usage.memory_mb, me.quota.memory_mb), usage_text(usage.memory_mb, me.quota.memory_mb, &memory, None), theme))
        .child(usage_bar("Disk".into(), share(usage.disk_gb, me.quota.disk_gb), usage_text(usage.disk_gb, me.quota.disk_gb, &disk, None), theme))
}

fn usage_bar(label: String, fraction: f64, detail: String, theme: &Theme) -> impl IntoElement {
    let fraction = fraction.clamp(0., 1.) as f32;
    let color = if fraction > 0.9 { theme.danger } else if fraction > 0.75 { theme.warning } else { theme.text };
    div()
        .flex()
        .items_center()
        .gap_3()
        .text_size(px(12.))
        .child(div().w(px(150.)).flex_none().truncate().text_color(theme.muted).child(label))
        .child(
            div()
                .flex_1()
                .h(px(4.))
                .rounded_full()
                .bg(theme.field)
                .child(div().h_full().w(gpui::relative(fraction)).rounded_full().bg(color.opacity(0.85))),
        )
        .child(div().w(px(40.)).flex_none().text_color(theme.text).child(format!("{:.0}%", fraction * 100.)))
        .child(div().w(px(110.)).flex_none().text_color(theme.faint).truncate().child(detail))
}
