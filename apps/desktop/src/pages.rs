use gpui::{AnyElement, Context, FontWeight, SharedString, Window, div, prelude::*, px};

use crate::palette::Command;
use crate::store::sessions_of;
use crate::theme::{ActiveTheme, Theme};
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
