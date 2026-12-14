use std::ops::Range;

use gpui::{
    App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString, Subscription,
    UniformListScrollHandle, Window, div, prelude::*, px, uniform_list,
};

use crate::input::{InputEvent, TextInput};
use crate::theme::ActiveTheme;
use crate::ui;

#[derive(Clone, Debug, PartialEq)]
pub enum Command {
    NewSession,
    NewSandbox,
    Home,
    Routines,
    ToggleTheme,
    SystemTheme,
    ToggleSidebar,
    Refresh,
    SignOut,
    NextAttention,
    OpenSession(String, String),
    OpenSandbox(String),
    StartSandbox(String),
    StopSandbox(String),
    RenameSandbox(String),
    OpenTerminal(String),
    OpenDesktop(String),
    OpenPreview(String, u16),
    RunRoutine(String),
    OpenDashboard,
    Quit,
}

#[derive(Clone)]
pub struct PaletteItem {
    pub label: SharedString,
    pub detail: SharedString,
    pub group: &'static str,
    pub shortcut: Option<&'static str>,
    pub command: Command,
}

pub enum PaletteEvent {
    Run(Command),
    Dismiss,
}

pub struct Palette {
    input: Entity<TextInput>,
    items: Vec<PaletteItem>,
    matches: Vec<(usize, Vec<usize>)>,
    selected: usize,
    scroll: UniformListScrollHandle,
    _subscription: Subscription,
}

impl EventEmitter<PaletteEvent> for Palette {}

impl Palette {
    pub fn new(items: Vec<PaletteItem>, placeholder: &str, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let placeholder = placeholder.to_string();
        let input = cx.new(|cx| TextInput::new(cx, placeholder));
        let subscription = cx.subscribe_in(&input, window, |this: &mut Self, _, event, _, cx| match event {
            InputEvent::Changed => this.filter(cx),
            InputEvent::Submit => this.confirm(cx),
            InputEvent::Cancel => cx.emit(PaletteEvent::Dismiss),
            InputEvent::Up => this.select(-1, cx),
            InputEvent::Down => this.select(1, cx),
        });
        input.read(cx).focus_handle(cx).focus(window, cx);
        let mut palette = Self {
            input,
            items,
            matches: Vec::new(),
            selected: 0,
            scroll: UniformListScrollHandle::new(),
            _subscription: subscription,
        };
        palette.filter(cx);
        palette
    }

    fn filter(&mut self, cx: &mut Context<Self>) {
        let query = self.input.read(cx).text().to_lowercase();
        let mut scored: Vec<(i64, usize, Vec<usize>)> = self
            .items
            .iter()
            .enumerate()
            .filter_map(|(i, item)| {
                if query.is_empty() {
                    return Some((0, i, Vec::new()));
                }
                let haystack = format!("{} {}", item.label, item.detail);
                fuzzy(&query, &haystack).map(|(score, positions)| {
                    let label_len = item.label.len();
                    (score, i, positions.into_iter().filter(|p| *p < label_len).collect())
                })
            })
            .collect();
        if !query.is_empty() {
            scored.sort_by(|a, b| b.0.cmp(&a.0).then(a.1.cmp(&b.1)));
        }
        self.matches = scored.into_iter().map(|(_, i, p)| (i, p)).take(400).collect();
        self.selected = 0;
        self.scroll.scroll_to_item(0, gpui::ScrollStrategy::Top);
        cx.notify();
    }

    fn select(&mut self, delta: isize, cx: &mut Context<Self>) {
        if self.matches.is_empty() {
            return;
        }
        let len = self.matches.len() as isize;
        self.selected = ((self.selected as isize + delta).rem_euclid(len)) as usize;
        self.scroll.scroll_to_item(self.selected, gpui::ScrollStrategy::Nearest);
        cx.notify();
    }

    fn confirm(&mut self, cx: &mut Context<Self>) {
        if let Some((index, _)) = self.matches.get(self.selected) {
            cx.emit(PaletteEvent::Run(self.items[*index].command.clone()));
        }
    }

    fn render_rows(&mut self, range: Range<usize>, _: &mut Window, cx: &mut Context<Self>) -> Vec<gpui::AnyElement> {
        let theme = *cx.theme();
        range
            .filter_map(|row| {
                let (index, positions) = self.matches.get(row)?.clone();
                let item = self.items.get(index)?.clone();
                let selected = row == self.selected;
                let highlights: Vec<_> = positions
                    .iter()
                    .filter_map(|p| {
                        let end = item.label[*p..].chars().next().map(|c| p + c.len_utf8())?;
                        Some((*p..end, gpui::HighlightStyle { color: Some(theme.accent), font_weight: Some(FontWeight::SEMIBOLD), ..Default::default() }))
                    })
                    .collect();
                Some(div().w_full().px_1p5().child(
                    div()
                        .id(("palette-row", row))
                        .w_full()
                        .h(px(34.))
                        .px_2p5()
                        .flex()
                        .items_center()
                        .gap_3()
                        .rounded(px(6.))
                        .cursor_pointer()
                        .when(selected, |d| d.bg(theme.selected))
                        .when(!selected, |d| d.hover(|s| s.bg(theme.hover)))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.selected = row;
                            this.confirm(cx);
                        }))
                        .child(
                            div()
                                .flex_none()
                                .w(px(64.))
                                .text_size(px(11.))
                                .text_color(theme.faint)
                                .child(item.group),
                        )
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .items_baseline()
                                .gap_2()
                                .child(
                                    div()
                                        .flex_none()
                                        .max_w(px(360.))
                                        .truncate()
                                        .text_size(px(13.))
                                        .text_color(theme.text)
                                        .child(gpui::StyledText::new(item.label.clone()).with_highlights(highlights)),
                                )
                                .child(div().flex_1().min_w_0().truncate().text_size(px(12.)).text_color(theme.faint).child(item.detail.clone())),
                        )
                        .when_some(item.shortcut, |d, keys| d.child(ui::kbd(keys, cx))),
                ).into_any_element())
            })
            .collect()
    }
}

pub fn fuzzy(query: &str, haystack: &str) -> Option<(i64, Vec<usize>)> {
    let lower = haystack.to_lowercase();
    if lower.len() != haystack.len() {
        return lower.contains(query).then(|| (10, Vec::new()));
    }
    let bytes = lower.as_bytes();
    let mut positions = Vec::with_capacity(query.len());
    let mut score = 0i64;
    let mut cursor = 0usize;
    let mut previous: Option<usize> = None;
    for qc in query.chars() {
        if qc == ' ' {
            continue;
        }
        let mut found = None;
        let mut i = cursor;
        while i < lower.len() {
            if !lower.is_char_boundary(i) {
                i += 1;
                continue;
            }
            let c = lower[i..].chars().next()?;
            if c == qc {
                found = Some(i);
                break;
            }
            i += c.len_utf8();
        }
        let at = found?;
        let boundary = at == 0 || matches!(bytes[at - 1], b' ' | b'-' | b'_' | b'/' | b'.' | b'(');
        score += 10;
        if boundary {
            score += 18;
        }
        if previous.is_some_and(|p| p + 1 == at) {
            score += 14;
        }
        if at == 0 {
            score += 10;
        }
        score -= (at.saturating_sub(cursor) as i64).min(12);
        positions.push(at);
        previous = Some(at);
        cursor = at + qc.len_utf8();
    }
    if lower.contains(query) {
        score += 40;
    }
    Some((score - (haystack.len() as i64 / 8), positions))
}

impl Focusable for Palette {
    fn focus_handle(&self, cx: &App) -> FocusHandle {
        self.input.read(cx).focus_handle(cx)
    }
}

impl Render for Palette {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let count = self.matches.len();
        let height = (count.min(10) as f32 * 34.).max(34.) + 8.;
        div()
            .w(px(640.))
            .rounded(px(12.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_lg()
            .overflow_hidden()
            .flex()
            .flex_col()
            .child(
                div()
                    .px_4()
                    .py_3()
                    .border_b_1()
                    .border_color(theme.border)
                    .text_size(px(14.))
                    .line_height(px(20.))
                    .text_color(theme.text)
                    .child(self.input.clone()),
            )
            .child(if count == 0 {
                div().h(px(48.)).flex().items_center().justify_center().text_size(px(13.)).text_color(theme.faint).child("No matches").into_any_element()
            } else {
                div()
                    .h(px(height)).overflow_hidden()
                    .py_1()
                    .child(
                        uniform_list("palette", count, cx.processor(|this, range, window, cx| this.render_rows(range, window, cx)))
                            .track_scroll(&self.scroll)
                            .size_full(),
                    )
                    .into_any_element()
            })
            .child(
                div()
                    .h(px(30.))
                    .px_3()
                    .flex()
                    .items_center()
                    .gap_3()
                    .border_t_1()
                    .border_color(theme.border)
                    .text_size(px(11.))
                    .text_color(theme.faint)
                    .child("↑↓ to move")
                    .child("↵ to run")
                    .child("Esc to close"),
            )
    }
}

#[cfg(test)]
mod tests {
    use super::fuzzy;

    #[test]
    fn ranks_prefixes_and_words() {
        let start = fuzzy("ns", "New session").unwrap().0;
        let middle = fuzzy("ns", "Open sandbox settings").unwrap().0;
        assert!(start > middle);
        assert!(fuzzy("xyz", "New session").is_none());
    }
}
