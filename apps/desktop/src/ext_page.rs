use gpui::{AnyElement, Context, Entity, FontWeight, Hsla, SharedString, Subscription, Window, div, prelude::*, px};

use crate::api::{ApiResult, FieldKind, Page, PageAction, PageActionResult, PageChoice, PageRef, PageSection, PageStat, PageTable, Tone};
use crate::dialogs::Dialog;
use crate::input::{InputEvent, TextInput};
use crate::markdown;
use crate::pages::{column, heading, page};
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

struct Field {
    name: String,
    label: String,
    kind: FieldKind,
    required: bool,
    server_value: String,
    input: Entity<TextInput>,
}

pub struct ExtPage {
    pub page_ref: PageRef,
    page: Option<Page>,
    blocks: Vec<Vec<markdown::Block>>,
    error: Option<String>,
    loading: bool,
    fields: Vec<Vec<Field>>,
    running: Option<RunningAction>,
    running_slow: bool,
    pending: Option<(usize, PageAction)>,
    reload_on_focus: bool,
    _subscriptions: Vec<Subscription>,
}

#[derive(Clone, PartialEq)]
struct RunningAction {
    section: usize,
    id: String,
    values: std::collections::BTreeMap<String, String>,
}

impl RunningAction {
    fn of(section: usize, action: &PageAction) -> Self {
        Self { section, id: action.id.clone(), values: action.values.clone() }
    }
}

impl ExtPage {
    pub fn new(page_ref: PageRef) -> Self {
        Self {
            page_ref,
            page: None,
            blocks: Vec::new(),
            error: None,
            loading: false,
            fields: Vec::new(),
            running: None,
            running_slow: false,
            pending: None,
            reload_on_focus: false,
            _subscriptions: Vec::new(),
        }
    }

    fn is(&self, extension: &str, id: &str) -> bool {
        self.page_ref.extension == extension && self.page_ref.id == id
    }
}

pub fn tone_color(tone: Tone, theme: &Theme) -> Option<Hsla> {
    match tone {
        Tone::None => None,
        Tone::Info => Some(theme.link),
        Tone::Success => Some(theme.success),
        Tone::Warning => Some(theme.warning),
        Tone::Error => Some(theme.danger),
    }
}

pub fn field_problem(label: &str, kind: FieldKind, required: bool, value: &str) -> Option<String> {
    let value = value.trim();
    let label = if label.trim().is_empty() { "This field" } else { label.trim() };
    if value.is_empty() {
        return required.then(|| format!("{label} is required."));
    }
    match kind {
        FieldKind::Email if !value.contains('@') || value.starts_with('@') || value.ends_with('@') || value.contains(char::is_whitespace) => Some(format!("{label}: type an email address, like you@example.com.")),
        FieldKind::Number if value.parse::<f64>().map_or(true, |n| !n.is_finite()) => Some(format!("{label}: type a number, like 10.")),
        _ => None,
    }
}

pub fn default_action(section: &PageSection) -> Option<&PageAction> {
    let enabled: Vec<&PageAction> = section.actions.iter().filter(|a| !a.disabled).collect();
    enabled.iter().find(|a| a.primary).copied().or_else(|| (enabled.len() == 1).then(|| enabled[0]))
}

impl Workspace {
    pub fn open_ext_page(&mut self, page_ref: PageRef, window: &mut Window, cx: &mut Context<Self>) {
        let same = self.ext_page.as_ref().is_some_and(|p| p.is(&page_ref.extension, &page_ref.id));
        if !same {
            self.ext_page = Some(ExtPage::new(page_ref.clone()));
        }
        self.navigate_public(Route::ExtPage(page_ref.extension.clone(), page_ref.id.clone()), window, cx);
        self.load_ext_page(window, cx);
    }

    pub fn open_server_link(&mut self, href: &str, window: &mut Window, cx: &mut Context<Self>) {
        let store = self.store.read(cx);
        let server = store.server.trim_end_matches('/');
        let path = href.strip_prefix(server).filter(|rest| rest.starts_with('/')).unwrap_or(href);
        let path = path.split(['?', '#']).next().unwrap_or(path);
        match store.ext_pages.iter().find(|p| !p.path.is_empty() && p.path == path).cloned() {
            Some(page_ref) => {
                self.store.update(cx, |store, cx| store.dismiss_toast(cx));
                self.open_ext_page(page_ref, window, cx);
            }
            None => cx.open_url(href),
        }
    }

    pub fn load_ext_page(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let Some(state) = self.ext_page.as_mut() else { return };
        state.loading = true;
        let path = state.page_ref.path();
        let key = (state.page_ref.extension.clone(), state.page_ref.id.clone());
        let task = self.store.update(cx, |store, cx| store.call(cx, move |c| c.get::<Page>(&path)));
        cx.spawn_in(window, async move |this, cx| {
            let result = task.await;
            this.update_in(cx, |this, window, cx| this.ext_page_loaded(key, result, window, cx)).ok();
        })
        .detach();
        cx.notify();
    }

    pub fn reload_ext_page_on_focus(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !window.is_window_active() || !matches!(self.route, Route::ExtPage(..)) {
            return;
        }
        let Some(state) = self.ext_page.as_mut().filter(|p| p.reload_on_focus) else { return };
        state.reload_on_focus = false;
        self.load_ext_page(window, cx);
    }

    fn ext_page_loaded(&mut self, key: (String, String), result: ApiResult<Page>, window: &mut Window, cx: &mut Context<Self>) {
        let Some(state) = self.ext_page.as_mut().filter(|p| p.is(&key.0, &key.1)) else { return };
        state.loading = false;
        let page = match result {
            Ok(page) => page,
            Err(error) if error.unauthorized() => {
                self.store.update(cx, |store, cx| store.fail("", error, cx));
                return;
            }
            Err(error) => {
                if state.page.is_some() {
                    let title = format!("Could not refresh {}", state.page_ref.title);
                    self.store.update(cx, |store, cx| store.fail(&title, error, cx));
                } else {
                    state.error = Some(error.message);
                }
                cx.notify();
                return;
            }
        };
        let mut previous: Vec<Field> = std::mem::take(&mut state.fields).into_iter().flatten().collect();
        let mut subscriptions = Vec::new();
        let mut fields = Vec::new();
        for (section_ix, section) in page.sections.iter().enumerate() {
            let mut list = Vec::new();
            for field in &section.fields {
                let kept = previous.iter().position(|f| f.name == field.name).map(|i| previous.remove(i));
                let input = match kept {
                    Some(old) => {
                        let edited = old.input.read(cx).text() != old.server_value;
                        if !edited {
                            let value = field.value.clone();
                            old.input.update(cx, |input, cx| input.set_text(value, cx));
                        }
                        old.input.clone()
                    }
                    None => {
                        let placeholder = if field.placeholder.is_empty() { field.label.clone() } else { field.placeholder.clone() };
                        let value = field.value.clone();
                        cx.new(|cx| {
                            let mut input = TextInput::new(cx, placeholder);
                            input.set_text(value, cx);
                            input
                        })
                    }
                };
                subscriptions.push(cx.subscribe_in(&input, window, move |this: &mut Self, _, event: &InputEvent, window, cx| {
                    if let InputEvent::Submit = event {
                        this.submit_ext_section(section_ix, window, cx);
                    }
                }));
                list.push(Field { name: field.name.clone(), label: field.label.clone(), kind: field.kind, required: field.required, server_value: field.value.clone(), input });
            }
            fields.push(list);
        }
        state.blocks = page.sections.iter().map(|s| if s.text.is_empty() { Vec::new() } else { markdown::parse(&s.text) }).collect();
        state.fields = fields;
        state._subscriptions = subscriptions;
        state.error = None;
        state.page = Some(page);
        cx.notify();
    }

    fn submit_ext_section(&mut self, section_ix: usize, window: &mut Window, cx: &mut Context<Self>) {
        let action = self.ext_page.as_ref().and_then(|p| p.page.as_ref()).and_then(|p| p.sections.get(section_ix)).and_then(default_action).cloned();
        if let Some(action) = action {
            self.press_ext_action(section_ix, action, window, cx);
        }
    }

    fn press_ext_action(&mut self, section_ix: usize, action: PageAction, window: &mut Window, cx: &mut Context<Self>) {
        let Some(state) = self.ext_page.as_mut() else { return };
        if action.disabled || state.running.is_some() {
            return;
        }
        let problem = state.fields.get(section_ix).into_iter().flatten().find_map(|f| field_problem(&f.label, f.kind, f.required, f.input.read(cx).text()));
        if let Some(problem) = problem {
            self.store.update(cx, |store, cx| store.toast("Check the field first", Some(problem), true, cx));
            return;
        }
        if action.confirm.is_empty() {
            self.run_ext_action(section_ix, action, window, cx);
            return;
        }
        state.pending = Some((section_ix, action.clone()));
        let title = format!("{}?", action.label.trim_end_matches(['.', '…']));
        let dialog = cx.new(|cx| Dialog::confirm_action(title, action.confirm.clone(), action.label.clone(), action.danger, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    pub fn confirm_ext_action(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if let Some((section_ix, action)) = self.ext_page.as_mut().and_then(|p| p.pending.take()) {
            self.run_ext_action(section_ix, action, window, cx);
        }
    }

    fn run_ext_action(&mut self, section_ix: usize, action: PageAction, window: &mut Window, cx: &mut Context<Self>) {
        let Some(state) = self.ext_page.as_mut() else { return };
        let values: Vec<(String, String)> = state.fields.get(section_ix).into_iter().flatten().map(|f| (f.name.clone(), f.input.read(cx).text().to_string())).collect();
        let body = action.body(values.iter().map(|(k, v)| (k.as_str(), v.as_str())));
        let path = state.page_ref.action_path(&action.id);
        let key = (state.page_ref.extension.clone(), state.page_ref.id.clone());
        let running = RunningAction::of(section_ix, &action);
        state.running = Some(running.clone());
        state.running_slow = false;
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(std::time::Duration::from_millis(300)).await;
            this.update(cx, |this, cx| {
                if let Some(state) = this.ext_page.as_mut().filter(|p| p.running.as_ref() == Some(&running)) {
                    state.running_slow = true;
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
        let task = self.store.update(cx, |store, cx| store.call(cx, move |c| c.post::<PageActionResult>(&path, body)));
        cx.spawn_in(window, async move |this, cx| {
            let result = task.await;
            this.update_in(cx, |this, window, cx| this.ext_action_done(key, action, result, window, cx)).ok();
        })
        .detach();
        cx.notify();
    }

    fn ext_action_done(&mut self, key: (String, String), action: PageAction, result: ApiResult<PageActionResult>, window: &mut Window, cx: &mut Context<Self>) {
        let current = self.ext_page.as_mut().filter(|p| p.is(&key.0, &key.1));
        let current = match current {
            Some(state) => {
                state.running = None;
                state.running_slow = false;
                true
            }
            None => false,
        };
        match result {
            Ok(result) => {
                let link = result.link().map(str::to_string);
                let message = result.message.trim().to_string();
                let error = result.tone == Tone::Error;
                let (title, detail) = match (&link, message.is_empty()) {
                    (Some(_), true) => ("Opened in your browser".to_string(), Some("This page updates when you come back.".to_string())),
                    (Some(_), false) => (message, Some("Finish in your browser. This page updates when you come back.".to_string())),
                    (None, true) => (format!("{} done", action.label), None),
                    (None, false) => (message, None),
                };
                if let Some(link) = &link {
                    cx.open_url(link);
                    if let Some(state) = self.ext_page.as_mut().filter(|_| current) {
                        state.reload_on_focus = true;
                    }
                }
                self.store.update(cx, |store, cx| store.toast(title, detail, error, cx));
                if current {
                    self.load_ext_page(window, cx);
                }
            }
            Err(error) => {
                let label = action.label.clone();
                self.store.update(cx, |store, cx| store.fail(&label, error, cx));
            }
        }
        cx.notify();
    }

    pub fn render_ext_page(&mut self, extension: &str, id: &str, _: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let Some(state) = self.ext_page.as_ref().filter(|p| p.is(extension, id)) else {
            return page("ext-page-missing", &theme).child(ui::empty_state("Page not found", "Open it again from Settings.", None, cx)).into_any_element();
        };
        let page_ref = state.page_ref.clone();
        let title = state.page.as_ref().map(|p| p.title.clone()).filter(|t| !t.trim().is_empty()).unwrap_or_else(|| page_ref.title.clone());
        let web = page_ref.path.starts_with('/').then(|| page_ref.path.clone());
        let store_entity = self.store.clone();
        let action = web.map(|path| button("ext-page-web", "Open in browser").icon(Icon::External).small().ghost().on_click(move |_, _, cx| store_entity.update(cx, |store, cx| store.open_dashboard(&path, cx))).into_any_element());
        let crumb = div()
            .flex()
            .items_center()
            .gap_1()
            .text_size(px(12.5))
            .text_color(theme.faint)
            .child(
                div()
                    .id("ext-page-back")
                    .cursor_pointer()
                    .hover(|s| s.text_color(theme.text))
                    .child("Settings")
                    .on_click(cx.listener(|this, _, window, cx| this.navigate_public(Route::Settings, window, cx))),
            )
            .child(ui::icon(Icon::ChevronRight, 12., theme.faint))
            .child(div().text_color(theme.muted).child(title.clone()));
        let mut body = column().child(div().flex().flex_col().gap_3().child(crumb).child(heading(&title, String::new(), action, &theme)));
        match (&state.page, &state.error) {
            (None, Some(error)) => {
                body = body.child(
                    notice(theme.danger, &theme)
                        .p_4()
                        .flex()
                        .items_center()
                        .gap_3()
                        .child(div().flex_1().text_size(px(13.)).line_height(px(19.)).text_color(theme.text).child(error.clone()))
                        .child(button("ext-page-retry", if state.loading { "Loading…" } else { "Try again" }).small().disabled(state.loading).on_click(cx.listener(|this, _, window, cx| this.load_ext_page(window, cx)))),
                );
            }
            (None, None) => body = body.child(div().text_size(px(13.)).text_color(theme.faint).child("Loading…")),
            (Some(page_data), _) => {
                if page_data.sections.is_empty() {
                    body = body.child(div().text_size(px(13.)).text_color(theme.faint).child("Nothing here yet."));
                }
                for (ix, section) in page_data.sections.iter().enumerate() {
                    body = body.child(self.render_ext_section(ix, section, state, &theme, cx));
                }
            }
        }
        page("ext-page", &theme).child(body).into_any_element()
    }

    fn render_ext_section(&self, ix: usize, section: &PageSection, state: &ExtPage, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let tone = tone_color(section.tone, theme);
        let busy = state.running.is_some() && state.running_slow;
        let fields = state.fields.get(ix).map(Vec::as_slice).unwrap_or(&[]);
        let blocks = state.blocks.get(ix).map(Vec::as_slice).unwrap_or(&[]);
        let mut parts: Vec<AnyElement> = Vec::new();
        if !blocks.is_empty() {
            let mut text = div().p_4().flex().flex_col().gap_2().text_color(theme.text);
            for (block_ix, block) in blocks.iter().enumerate() {
                text = text.child(crate::transcript::render_block(100_000 + ix, block_ix, block, theme));
            }
            parts.push(text.into_any_element());
        }
        if let Some(table) = &section.table {
            parts.push(render_table(ix, table, theme));
        }
        let card_actions = !blocks.is_empty() || section.table.is_some() || !fields.is_empty();
        let mut actions = (!section.actions.is_empty()).then(|| {
            div().flex().flex_wrap().gap_2().children(section.actions.iter().enumerate().map(|(i, action)| self.action_button(("ext-action", ix * 100 + i), ix, action, busy, false, state, cx)))
        });
        if !fields.is_empty() || (card_actions && actions.is_some()) {
            let mut form = div().p_4().flex().flex_col().gap_3();
            for field in fields {
                form = form.child(
                    div()
                        .flex()
                        .flex_col()
                        .gap_1p5()
                        .child(div().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(if field.required { format!("{} (required)", field.label) } else { field.label.clone() }))
                        .child(
                            div()
                                .max_w(px(380.))
                                .rounded(px(8.))
                                .border_1()
                                .border_color(theme.border_strong)
                                .bg(theme.app)
                                .px_3()
                                .py_1p5()
                                .text_size(px(13.))
                                .line_height(px(19.))
                                .text_color(theme.text)
                                .child(field.input.clone()),
                        ),
                );
            }
            parts.push(form.children(actions.take()).into_any_element());
        }
        let mut column = div().flex().flex_col().gap_2p5();
        if !section.title.is_empty() || !section.note.is_empty() {
            column = column.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .when(!section.title.is_empty(), |d| d.child(ui::group_title(section.title.clone(), cx)))
                    .when(!section.note.is_empty(), |d| d.child(div().text_size(px(12.)).line_height(px(17.)).text_color(theme.faint).child(section.note.clone()))),
            );
        }
        if !section.stats.is_empty() {
            column = column.child(div().flex().flex_wrap().gap_3().children(section.stats.iter().map(|stat| render_stat(stat, theme))));
        }
        if !parts.is_empty() {
            let mut card = match tone {
                Some(color) => notice(color, theme),
                None => ui::grouped(theme),
            };
            for (i, part) in parts.into_iter().enumerate() {
                card = card.child(div().when(i > 0, |d| d.border_t_1().border_color(tone.map(|c| c.opacity(0.25)).unwrap_or(theme.border))).child(part));
            }
            column = column.child(card);
        }
        if !section.choices.is_empty() {
            column = column.child(div().flex().gap_3().children(section.choices.iter().enumerate().map(|(i, choice)| self.render_choice(ix, i, choice, busy, state, theme, cx))));
        }
        column = column.children(actions);
        if !section.footnote.is_empty() {
            column = column.child(div().text_size(px(12.)).line_height(px(17.)).text_color(theme.faint).child(section.footnote.clone()));
        }
        column.into_any_element()
    }

    fn action_button(&self, id: impl Into<gpui::ElementId>, section_ix: usize, action: &PageAction, busy: bool, full: bool, state: &ExtPage, cx: &mut Context<Self>) -> AnyElement {
        let running = state.running_slow && state.running.as_ref() == Some(&RunningAction::of(section_ix, action));
        let label: SharedString = if running { "Working…".into() } else { action.label.clone().into() };
        let mut b = button(id, label).danger(action.danger).disabled(action.disabled || busy);
        if action.primary {
            b = b.primary();
        }
        if full {
            b = b.full_width();
        }
        let action = action.clone();
        b.on_click(cx.listener(move |this, _, window, cx| this.press_ext_action(section_ix, action.clone(), window, cx))).into_any_element()
    }

    fn render_choice(&self, section_ix: usize, i: usize, choice: &PageChoice, busy: bool, state: &ExtPage, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        div()
            .flex_1()
            .min_w_0()
            .rounded(px(10.))
            .border_1()
            .border_color(if choice.current { theme.text.opacity(0.55) } else { theme.border })
            .bg(theme.surface)
            .p_4()
            .flex()
            .flex_col()
            .gap_3()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(div().flex_1().min_w_0().truncate().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(choice.title.clone()))
                            .when(choice.current, |d| d.child(ui::chip("Current", theme.success))),
                    )
                    .when(!choice.detail.is_empty(), |d| d.child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(choice.detail.clone()))),
            )
            .child(div().flex_1().flex().flex_col().gap_1p5().children(choice.points.iter().map(|point| {
                div()
                    .flex()
                    .items_start()
                    .gap_2()
                    .text_size(px(12.5))
                    .line_height(px(17.))
                    .text_color(theme.text)
                    .child(div().pt(px(2.)).child(ui::icon(Icon::Check, 13., theme.faint)))
                    .child(div().flex_1().min_w_0().child(point.clone()))
            })))
            .children(choice.action.as_ref().map(|action| self.action_button(("ext-choice", section_ix * 100 + i), section_ix, action, busy, true, state, cx)))
            .into_any_element()
    }
}

fn notice(color: Hsla, theme: &Theme) -> gpui::Div {
    div()
        .w_full()
        .rounded(px(10.))
        .bg(color.opacity(if theme.dark { 0.1 } else { 0.07 }))
        .border_1()
        .border_color(color.opacity(0.3))
        .flex()
        .flex_col()
        .overflow_hidden()
}

fn render_stat(stat: &PageStat, theme: &Theme) -> AnyElement {
    let color = tone_color(stat.tone, theme).unwrap_or(theme.text);
    div()
        .flex_1()
        .min_w(px(150.))
        .rounded(px(10.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .px_3p5()
        .py_3()
        .flex()
        .flex_col()
        .gap_1()
        .child(div().text_size(px(12.)).text_color(theme.muted).child(stat.label.clone()))
        .child(div().text_size(px(20.)).line_height(px(26.)).font_weight(FontWeight::SEMIBOLD).text_color(color).child(stat.value.clone()))
        .when(!stat.note.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(stat.note.clone())))
        .into_any_element()
}

fn render_table(section_ix: usize, table: &PageTable, theme: &Theme) -> AnyElement {
    let cell = |text: String, numeric: bool| {
        div().flex_1().min_w_0().truncate().when(numeric, |d| d.flex().justify_end()).child(text)
    };
    let mut out = div().flex().flex_col();
    if table.columns.iter().any(|c| !c.label.is_empty()) {
        out = out.child(
            div()
                .px_4()
                .py_2()
                .flex()
                .gap_4()
                .text_size(px(12.))
                .font_weight(FontWeight::MEDIUM)
                .text_color(theme.faint)
                .children(table.columns.iter().map(|c| cell(c.label.clone(), c.numeric))),
        );
    }
    if table.rows.is_empty() {
        let empty = if table.empty.is_empty() { "Nothing yet.".to_string() } else { table.empty.clone() };
        return out.child(div().px_4().py_3().border_t_1().border_color(theme.border).text_size(px(13.)).text_color(theme.faint).child(empty)).into_any_element();
    }
    for (i, row) in table.rows.iter().enumerate() {
        let href = Some(row.href.clone()).filter(|h| h.starts_with("https://") || h.starts_with("http://"));
        let mut line = div()
            .id(("ext-row", section_ix * 10_000 + i))
            .px_4()
            .py_2()
            .flex()
            .gap_4()
            .border_t_1()
            .border_color(theme.border)
            .text_size(px(13.))
            .text_color(theme.text)
            .when(row.strong, |d| d.font_weight(FontWeight::SEMIBOLD))
            .children(row.cells.iter().enumerate().map(|(c, text)| cell(text.clone(), table.columns.get(c).is_some_and(|col| col.numeric))));
        if let Some(href) = href {
            line = line.cursor_pointer().hover(|s| s.bg(theme.hover)).on_click(move |_, _, cx| cx.open_url(&href));
        }
        out = out.child(line);
    }
    out.into_any_element()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn checks_fields_like_a_form() {
        assert_eq!(field_problem("Email", FieldKind::Email, true, "  "), Some("Email is required.".into()));
        assert_eq!(field_problem("Email", FieldKind::Email, false, ""), None);
        assert!(field_problem("Email", FieldKind::Email, false, "nope").is_some());
        assert!(field_problem("Email", FieldKind::Email, false, "a b@c.d").is_some());
        assert_eq!(field_problem("Email", FieldKind::Email, true, "a@b.c"), None);
        assert!(field_problem("Amount", FieldKind::Number, true, "ten").is_some());
        assert_eq!(field_problem("Amount", FieldKind::Number, true, "10.5"), None);
        assert_eq!(field_problem("Name", FieldKind::Text, false, "anything"), None);
    }

    #[test]
    fn enter_runs_the_primary_or_only_button() {
        let action = |id: &str, primary: bool, disabled: bool| PageAction { id: id.into(), label: id.into(), primary, disabled, ..Default::default() };
        let mut section = PageSection { actions: vec![action("save", false, false), action("pay", true, false)], ..Default::default() };
        assert_eq!(default_action(&section).map(|a| a.id.as_str()), Some("pay"));
        section.actions = vec![action("save", false, false), action("other", false, false)];
        assert!(default_action(&section).is_none());
        section.actions = vec![action("save", false, false), action("pay", true, true)];
        assert_eq!(default_action(&section).map(|a| a.id.as_str()), Some("save"));
        section.actions.clear();
        assert!(default_action(&section).is_none());
    }
}
