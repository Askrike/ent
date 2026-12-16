use gpui::{AnyElement, App, Context, FontWeight, SharedString, Window, div, prelude::*, px};

use crate::api;
use crate::dialogs::Kind;
use crate::palette::Command;
use crate::settings::ThemeChoice;
use crate::store::{UpdateState, sessions_of};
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
        sandboxes.sort_by_key(|s| (!s.running(), s.name.clone()));
        let running = sandboxes.iter().filter(|s| s.running()).count();
        let mut subtitle = format!("{running} of {} running", sandboxes.len());
        if let Some(me) = &store.me {
            if me.quota.cpus > 0 {
                subtitle.push_str(&format!(
                    " · using {} of {} CPUs, {} of {} memory",
                    me.usage.cpus,
                    me.quota.cpus,
                    gb(me.usage.memory_mb),
                    gb(me.quota.memory_mb)
                ));
            } else if me.usage.cpus > 0 {
                subtitle.push_str(&format!(" · {} CPUs and {} memory in use", me.usage.cpus, gb(me.usage.memory_mb)));
            }
        }
        let new_button = button("sandboxes-new", "New sandbox")
            .icon(Icon::Plus)
            .primary()
            .shortcut("secondary-shift-n")
            .on_click(cx.listener(|this, _, window, cx| this.run(Command::NewSandbox, window, cx)))
            .into_any_element();
        let mut list = ui::grouped(&theme);
        if sandboxes.is_empty() {
            list = list.child(div().p_5().text_size(px(13.)).text_color(theme.faint).child(if store.loaded { "No sandboxes yet. Press New sandbox to make one: Claude works inside it." } else { "Loading…" }));
        }
        for (i, sandbox) in sandboxes.iter().enumerate() {
            let busy = sandbox.busy() || store.busy.contains(&sandbox.id);
            let sessions = if sandbox.running() { sessions_of(&store.sessions, &sandbox.id).len() } else { 0 };
            let stats = store.stats.get(&sandbox.id).filter(|_| sandbox.running()).cloned();
            let meta = format!(
                "{} · {} CPU · {}{}",
                if sandbox.size.is_empty() { "custom" } else { &sandbox.size },
                sandbox.cpus,
                gb(sandbox.memory_mb),
                if sessions > 0 { format!(" · {sessions} session{}", if sessions == 1 { "" } else { "s" }) } else { String::new() }
            );
            let usage: Option<SharedString> = stats.map(|s| format!("CPU {:.0}% · memory {:.1}/{:.0} GB", s.cpu, s.mem_used_mb / 1024., s.mem_total_mb / 1024.).into());
            let route = Route::Sandbox(sandbox.id.clone());
            let id = sandbox.id.clone();
            let running = sandbox.running();
            list = list.child(
                row(i, &theme)
                    .id(("sandbox-list-row", i))
                    .cursor_pointer()
                    .hover(|s| s.bg(theme.hover))
                    .on_click(cx.listener(move |this, _, window, cx| this.navigate_public(route.clone(), window, cx)))
                    .child(ui::dot(ui::sandbox_state_color(&sandbox.state, cx)))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().flex().items_baseline().gap_2().child(div().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(sandbox.name.clone())).when(!running, |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(sandbox.state.clone()))))
                            .child(div().text_size(px(12.)).text_color(theme.faint).truncate().child(meta)),
                    )
                    .when_some(usage, |d, usage| d.child(div().flex_none().text_size(px(12.)).text_color(theme.muted).child(usage)))
                    .child(if running {
                        button(("list-stop", i), "Stop").small().ghost().disabled(busy).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StopSandbox(id.clone()), window, cx))).into_any_element()
                    } else {
                        button(("list-start", i), if busy { "Working…" } else { "Start" }).small().disabled(busy).on_click(cx.listener(move |this, _, window, cx| this.run(Command::StartSandbox(id.clone()), window, cx))).into_any_element()
                    }),
            );
        }
        page("sandboxes", &theme).child(column().child(heading("Sandboxes", subtitle, Some(new_button), &theme)).child(list))
    }

    pub fn render_templates(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let mut templates = store.templates.clone();
        let loaded = store.templates_loaded;
        let sandboxes: Vec<(String, String)> = store.sandboxes.iter().map(|s| (s.name.clone(), s.id.clone())).collect();
        let zone = self.user_zone(cx);
        templates.sort_by_key(|t| t.name.to_lowercase());
        let list = if templates.is_empty() {
            let copied = self.sandbox_ui.copied.clone().unwrap_or_default();
            ui::grouped(&theme)
                .p_8()
                .items_center()
                .gap_2()
                .child(ui::icon(Icon::Template, 24., theme.faint))
                .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(if loaded { "No templates yet" } else { "Loading…" }))
                .when(loaded, |d| {
                    d.child(div().max_w(px(520.)).text_center().text_size(px(13.)).line_height(px(19.)).text_color(theme.muted).child("Prepare a sandbox once: clone the repo, install dependencies and sign in where needed. Then open it and choose Save as template. Every sandbox made from the template starts from a copy of that disk, and an optional setup command brings it up to date on first boot."))
                        .child(div().pt_2().child(button("templates-go", "Go to sandboxes").icon(Icon::Sandbox).primary().on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Sandboxes, window, cx)))))
                        .child(div().w(px(420.)).pt_2().child(self.copy_block("templates-empty-cli", "ent template save mossy-oak web-stack\nent new --from web-stack".to_string(), &copied, cx)))
                })
                .into_any_element()
        } else {
            let mut list = ui::grouped(&theme);
            for (i, template) in templates.iter().enumerate() {
                let version = if template.version > 0 { format!("v{}", template.version) } else { "\u{2014}".to_string() };
                let sized = template.cpus > 0 && template.memory_mb > 0 && template.disk_gb > 0;
                let source = sandboxes.iter().find(|(name, _)| *name == template.source_name).map(|(_, id)| id.clone());
                let name = template.name.clone();
                let doomed = template.clone();
                let mut meta = div().flex().items_center().gap_1p5().text_size(px(12.)).text_color(theme.faint).min_w_0().child(version.clone());
                if sized {
                    meta = meta.child("·").child(if template.size.is_empty() { "custom".to_string() } else { template.size.clone() }).child("·").child(crate::parts::size_summary(template.cpus, template.memory_mb, template.disk_gb));
                }
                if !template.source_name.is_empty() {
                    meta = meta.child("·").child("from").child(match source {
                        Some(id) => div().id(("template-source", i)).text_color(theme.link).cursor_pointer().child(template.source_name.clone()).on_click(cx.listener(move |this, _, window, cx| this.navigate(Route::Sandbox(id.clone()), window, cx))).into_any_element(),
                        None => div().child(template.source_name.clone()).into_any_element(),
                    });
                }
                if !template.node_name.is_empty() {
                    meta = meta.child("·").child(div().truncate().child(template.node_name.clone()));
                }
                let updated = crate::parts::format_date(&template.updated_at, &zone);
                meta = meta.child("·").child(div().id(("template-updated", i)).child(format!("updated {}", crate::parts::time_ago(&template.updated_at))).tooltip(move |_, cx| cx.new(|_| crate::parts::TipText(updated.clone().into())).into()));
                let state: Option<(String, gpui::Hsla)> = match template.state.as_str() {
                    "saving" => Some((if template.version > 0 { format!("Saving v{}", template.version + 1) } else { "Saving".into() }, theme.link)),
                    "failed" => Some(("Failed".into(), theme.danger)),
                    _ => None,
                };
                let error = (!template.error.is_empty()).then(|| if template.state == "failed" { template.error.clone() } else { format!("Last save failed, {version} kept: {}", template.error) });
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
                                .child(div().flex().items_center().gap_2().child(div().truncate().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(template.name.clone())).when_some(state, |d, (label, color)| d.child(ui::chip(label, color))))
                                .child(meta)
                                .when(!template.setup.is_empty(), |d| d.child(ui::mono(template.setup.clone()).text_size(px(11.5)).text_color(theme.faint).truncate()))
                                .when_some(error, |d, error| d.child(div().text_size(px(12.)).text_color(theme.danger).child(error))),
                        )
                        .child(
                            ui::icon_button(("template-delete", i), Icon::Trash, &theme)
                                .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Delete")).into())
                                .on_click(cx.listener(move |this, _, window, cx| this.ask_delete_template(doomed.clone(), window, cx))),
                        )
                        .when(template.version > 0, |d| {
                            d.child(button(("template-new", i), "New sandbox").icon(Icon::Plus).small().on_click(cx.listener(move |this, _, window, cx| this.run(Command::NewFromTemplate(name.clone()), window, cx))))
                        }),
                );
            }
            list.into_any_element()
        };
        page("templates", &theme).child(
            column()
                .child(heading("Templates", "Frozen copies of a prepared sandbox. New sandboxes and routine runs start from them in seconds.".into(), None, &theme))
                .child(list),
        )
    }

    fn ask_delete_template(&mut self, template: api::Template, window: &mut Window, cx: &mut Context<Self>) {
        let name = template.name.clone();
        self.confirm(
            format!("Delete {name}?"),
            "The saved disk is removed and new sandboxes can no longer start from it. Sandboxes already made from it are not affected. Routines that start from the template must be changed or deleted first.",
            "Delete template",
            true,
            move |this, _, cx| {
                let id = template.id.clone();
                let path = format!("/api/v1/templates/{}", api::escape(&id));
                let task = crate::parts::request(&this.store, cx, move |c| c.delete(&path));
                cx.spawn(async move |this, cx| {
                    let result = task.await;
                    this.update(cx, |this, cx| {
                        this.store.update(cx, |store, cx| match result {
                            Ok(()) => {
                                store.templates.retain(|t| t.id != id);
                                store.toast(format!("Deleted {name}"), Some("Sandboxes made from it keep running.".into()), false, cx);
                            }
                            Err(error) => store.toast(format!("Could not delete {name}"), Some(error.message), true, cx),
                        });
                    })
                    .ok();
                })
                .detach();
            },
            window,
            cx,
        );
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
