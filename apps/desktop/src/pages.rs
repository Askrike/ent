use gpui::{AnyElement, App, Context, FontWeight, Window, div, prelude::*, px};

use crate::api;
use crate::dialogs::Kind;
use crate::palette::Command;
use crate::settings::ThemeChoice;
use crate::new_sandbox::{Need, capitalize, format_memory, has_quota, owned_usage};
use crate::store::UpdateState;
use crate::time::parse_rfc3339;
use crate::theme::{ActiveTheme, Theme};
use crate::time::until;
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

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

fn section(title: &'static str, body: impl IntoElement, cx: &App) -> gpui::Div {
    div().flex().flex_col().gap_2p5().child(ui::group_title(title, cx)).child(body)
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
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let host = api::host_of(&store.server);
        let me = store.me.clone().unwrap_or_default();
        let admin = me.admin;
        let loaded = store.settings_loaded;
        let accounts = store.accounts.clone();
        let env = store.env.clone();
        let integrations = store.integrations.clone().unwrap_or_default();
        let update = store.update.clone();
        let links = store.settings_links.clone();
        let ext_pages = store.ext_pages.clone();
        let choice = self.theme_choice();
        let _ = window;

        let mut account = ui::grouped(&theme).child(
            row(0, &theme)
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .flex_col()
                        .gap_0p5()
                        .child(div().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(if me.name.is_empty() { me.login.clone() } else { me.name.clone() }))
                        .child(div().text_size(px(12.)).text_color(theme.faint).child(format!("@{} on {}", me.login, host))),
                )
                .child(button("settings-dashboard", "Open dashboard").icon(Icon::External).small().ghost().on_click(cx.listener(|this, _, window, cx| this.run(Command::OpenDashboard, window, cx))))
                .child(button("settings-signout", "Sign out").small().on_click(cx.listener(|this, _, window, cx| this.run(Command::SignOut, window, cx)))),
        );
        if me.quota.cpus > 0 {
            account = account.child(
                row(1, &theme).text_size(px(12.5)).text_color(theme.muted).child(format!(
                    "Using {} of {} CPUs, {} of {} memory and {} of {} GB disk",
                    me.usage.cpus,
                    me.quota.cpus,
                    gb(me.usage.memory_mb),
                    gb(me.quota.memory_mb),
                    me.usage.disk_gb,
                    me.quota.disk_gb
                )),
            );
        }
        for (i, link) in links.into_iter().enumerate() {
            let href = link.href.clone();
            account = account.child(
                row(1, &theme)
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(link.label.clone()))
                            .when(!link.description.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(link.description.clone()))),
                    )
                    .child(button(("settings-link", i), format!("Open {}", link.label.to_lowercase())).icon(Icon::External).small().on_click(move |_, _, cx| cx.open_url(&href))),
            );
        }
        for (i, page_ref) in ext_pages.into_iter().enumerate() {
            let title = page_ref.title.clone();
            account = account.child(
                row(1, &theme)
                    .id(("settings-page", i))
                    .cursor_pointer()
                    .hover(|s| s.bg(theme.hover))
                    .on_click(cx.listener(move |this, _, window, cx| this.open_ext_page(page_ref.clone(), window, cx)))
                    .child(div().flex_1().min_w_0().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(title))
                    .child(ui::icon(Icon::ChevronRight, 14., theme.faint)),
            );
        }
        if !me.timezone.is_empty() {
            account = account.child(row(2, &theme).text_size(px(12.5)).text_color(theme.muted).child(format!("Time zone: {}", me.timezone)));
        }
        let current = self.current_server().to_string();
        let mut servers = ui::grouped(&theme);
        for (i, saved) in self.saved_servers().iter().cloned().enumerate() {
            let this_one = saved.url == current;
            let who = if saved.login.is_empty() { String::new() } else { format!("@{} · ", saved.login) };
            let detail = if this_one { format!("{who}connected now") } else { format!("{who}saved") };
            let (switch_url, remove_url) = (saved.url.clone(), saved.url.clone());
            servers = servers.child(
                row(i, &theme)
                    .child(ui::dot(if this_one { theme.success } else { theme.faint }))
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
                    .when(!this_one, |d| {
                        d.child(button(("server-switch", i), "Switch").small().on_click(cx.listener(move |this, _, window, cx| this.run(Command::SwitchServer(switch_url.clone()), window, cx))))
                    })
                    .child(
                        button(("server-remove", i), if this_one { "Sign out" } else { "Remove" })
                            .small()
                            .ghost()
                            .on_click(cx.listener(move |this, _, window, cx| this.run(Command::RemoveServer(remove_url.clone()), window, cx))),
                    ),
            );
        }
        let server_count = self.saved_servers().len();
        servers = servers.child(
            row(server_count, &theme)
                .child(div().flex_1().min_w_0().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child("Keep sign-ins to several ent servers and switch between them here, from the server name at the bottom of the sidebar, or with the command palette."))
                .child(button("server-add", "Add a server").icon(Icon::Plus).small().on_click(cx.listener(|this, _, window, cx| this.run(Command::AddServer, window, cx)))),
        );

        let mut claude = ui::grouped(&theme);
        if accounts.is_empty() {
            let store_entity = self.store.clone();
            claude = claude.child(
                div()
                    .p_4()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(div().flex_1().min_w_0().text_size(px(13.)).text_color(theme.faint).child(if loaded { "No Claude account yet. Claude needs one to work: sign in with Claude in your browser, then come back." } else { "Loading…" }))
                    .when(loaded, |d| d.child(div().flex_none().child(button("claude-connect", "Sign in with Claude").icon(Icon::External).small().on_click(move |_, _, cx| store_entity.update(cx, |store, cx| store.open_dashboard("/settings", cx)))))),
            );
        }
        for (i, item) in accounts.iter().enumerate() {
            let title = [item.label.as_str(), item.account.as_str(), item.hint.as_str()].into_iter().find(|s| !s.is_empty()).unwrap_or("Claude account").to_string();
            let id = item.id.clone();
            let windows = item.usage.as_ref().map(|u| u.windows.clone()).unwrap_or_default();
            claude = claude.child(
                div()
                    .px_4()
                    .py_3()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_3()
                            .child(div().flex_1().min_w_0().truncate().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(title))
                            .child(div().text_size(px(12.)).text_color(theme.faint).child(if item.kind == "oauth" { "Subscription" } else { "API key" }))
                            .child(if item.active {
                                ui::chip("In use", theme.success).into_any_element()
                            } else {
                                button(("account-use", i), "Use this account").small().on_click(cx.listener(move |this, _, _, cx| {
                                    let id = id.clone();
                                    this.store.update(cx, |store, cx| store.activate_account(id, cx));
                                })).into_any_element()
                            }),
                    )
                    .children(windows.into_iter().map(|w| {
                        let resets = w.resets_at.as_deref().map(until).filter(|s| !s.is_empty()).map(|s| format!("resets {s}")).unwrap_or_default();
                        usage_bar(w.label.clone(), w.utilization / 100., resets, &theme)
                    })),
            );
        }

        let current_model = crate::models::choice(&integrations.session_model.model);
        let current_subagent = crate::models::choice(&integrations.session_model.subagent_model);
        let model_values: Vec<String> = crate::models::MODELS.iter().map(|m| m.value.to_string()).chain((!crate::models::MODELS.iter().any(|m| m.value == current_model)).then(|| current_model.clone())).collect();
        let next_model = model_values.iter().position(|m| *m == current_model).map(|i| model_values[(i + 1) % model_values.len()].clone()).unwrap_or_default();
        let subagent_values: Vec<String> = crate::models::subagent_values().into_iter().map(|v| v.0).collect();
        let next_subagent = subagent_values.iter().position(|m| *m == current_subagent).map(|i| subagent_values[(i + 1) % subagent_values.len()].clone()).unwrap_or_default();
        let (keep_subagent, keep_model) = (current_subagent.clone(), current_model.clone());
        let defaults = ui::grouped(&theme)
            .child(
                row(0, &theme)
                    .child(div().w(px(150.)).flex_none().text_size(px(13.)).text_color(theme.muted).child("Model for new sessions"))
                    .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.faint).child("Click to switch. You can pick others when starting a session."))
                    .child(ui::picker("settings-model", Some(Icon::Bot), crate::models::label(&current_model), "", &theme).on_click(cx.listener(move |this, _, _, cx| {
                        let (model, subagent) = (next_model.clone(), keep_subagent.clone());
                        this.store.update(cx, |store, cx| store.set_session_model(model, subagent, cx));
                    }))),
            )
            .child(
                row(1, &theme)
                    .child(div().w(px(150.)).flex_none().text_size(px(13.)).text_color(theme.muted).child("Subagents use"))
                    .child(div().flex_1())
                    .child(ui::picker("settings-subagents", None, crate::models::subagent_label(&current_subagent), "", &theme).on_click(cx.listener(move |this, _, _, cx| {
                        let (model, subagent) = (keep_model.clone(), next_subagent.clone());
                        this.store.update(cx, |store, cx| store.set_session_model(model, subagent, cx));
                    }))),
            )
            .child(
                row(1, &theme)
                    .child(div().w(px(150.)).flex_none().text_size(px(13.)).text_color(theme.muted).child("Git identity"))
                    .child(div().flex_1().min_w_0().truncate().text_size(px(13.)).text_color(theme.text).child(if integrations.git.name.is_empty() {
                        "From GitHub".to_string()
                    } else {
                        format!("{} <{}>", integrations.git.name, integrations.git.email)
                    })),
            )
            .child(
                row(2, &theme)
                    .child(div().w(px(150.)).flex_none().text_size(px(13.)).text_color(theme.muted).child("GitHub"))
                    .child(div().flex_1().min_w_0().truncate().text_size(px(13.)).text_color(theme.text).child(if integrations.github.installed {
                        let accounts = if integrations.github.accounts.is_empty() { vec![integrations.github.account.clone()] } else { integrations.github.accounts.clone() };
                        format!("Connected to {}", accounts.into_iter().filter(|a| !a.is_empty()).collect::<Vec<_>>().join(", "))
                    } else if integrations.github.configured {
                        "Not installed yet".to_string()
                    } else {
                        "Not set up on this server".to_string()
                    })),
            );

        let mut env_list = ui::grouped(&theme);
        if env.is_empty() {
            env_list = env_list.child(div().p_4().text_size(px(13.)).text_color(theme.faint).child(if loaded { "No variables yet. API keys and other secrets for your apps belong here." } else { "Loading…" }));
        }
        for (i, var) in env.iter().enumerate() {
            let key = var.key.clone();
            env_list = env_list.child(
                row(i, &theme)
                    .child(ui::mono(var.key.clone()).text_color(theme.text))
                    .child(div().flex_1().text_size(px(12.)).text_color(theme.faint).child(if var.secret { "secret" } else { "" }))
                    .child(button(("env-remove", i), "Remove").small().ghost().on_click(cx.listener(move |this, _, _, cx| {
                        let key = key.clone();
                        this.store.update(cx, |store, cx| store.delete_env(key, cx));
                    }))),
            );
        }
        let env_section = div()
            .flex()
            .flex_col()
            .gap_2p5()
            .child(
                div()
                    .flex()
                    .items_center()
                    .child(div().flex_1().child(ui::group_title("Environment", cx)))
                    .child(button("env-add", "Add variable").icon(Icon::Plus).small().on_click(cx.listener(|this, _, window, cx| this.open_single(Kind::EnvVar, "NAME=value", "", window, cx)))),
            )
            .child(env_list);

        let theme_option = |id: &'static str, label: &'static str, value: ThemeChoice, cx: &mut Context<Self>| {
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
                .on_click(cx.listener(move |this, _, window, cx| this.set_theme(value, window, cx)))
        };
        let quiet = self.quiet();
        let appearance = ui::grouped(&theme)
            .child(
                row(0, &theme)
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(13.)).text_color(theme.muted).child("Notifications"))
                            .child(div().text_size(px(12.)).text_color(theme.faint).child(if quiet { "Off." } else { "When Claude needs you or finishes, while ent is in the background." })),
                    )
                    .child(button("settings-notifications", if quiet { "Turn on" } else { "Turn off" }).small().on_click(cx.listener(move |this, _, _, cx| this.set_quiet(!quiet, cx)))),
            )
            .child(
                row(1, &theme)
                    .child(div().flex_1().text_size(px(13.)).text_color(theme.muted).child("Appearance"))
                    .child(
                        div()
                            .flex()
                            .p_0p5()
                            .gap_0p5()
                            .rounded(px(9.))
                            .bg(theme.field)
                            .child(theme_option("theme-system", "System", ThemeChoice::System, cx))
                            .child(theme_option("theme-light", "Light", ThemeChoice::Light, cx))
                            .child(theme_option("theme-dark", "Dark", ThemeChoice::Dark, cx)),
                    ),
            )
            .child(
                row(2, &theme)
                    .child(div().flex_1().text_size(px(13.)).text_color(theme.muted).child(match update {
                        UpdateState::Ready => format!("Version {} · a newer one is installed, restart to use it", crate::updater::version_label()),
                        UpdateState::Available(_) => format!("Version {} · a newer one is available", crate::updater::version_label()),
                        UpdateState::Idle => format!("Version {} · updates install by themselves", crate::updater::version_label()),
                    }))
                    .child(if update == UpdateState::Ready {
                        button("settings-restart", "Restart to update").small().primary().on_click(cx.listener(|this, _, window, cx| this.run(Command::RestartToUpdate, window, cx))).into_any_element()
                    } else {
                        button("settings-update", "Check for updates").small().on_click(cx.listener(|this, _, window, cx| this.run(Command::CheckForUpdates, window, cx))).into_any_element()
                    }),
            );

        page("settings", &theme).child(
            column()
                .child(heading("Settings", if admin { "Your account, Claude, environment and this app. Workers, users and API tokens are in the web dashboard." } else { "Your account, Claude, environment and this app." }.into(), None, &theme))
                .child(section("Account", account, cx))
                .child(section("Servers", servers, cx))
                .child(section("Claude Code", claude, cx))
                .child(section("Defaults", defaults, cx))
                .child(env_section)
                .child(section("This app", appearance, cx)),
        )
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
