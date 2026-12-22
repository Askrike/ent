use std::ops::Range;

use gpui::{
    App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString, Subscription,
    UniformListScrollHandle, Window, div, prelude::*, px, uniform_list,
};

use crate::input::{InputEvent, TextInput};
use crate::theme::ActiveTheme;
use crate::ui::{self, Icon};

#[derive(Clone, Debug, PartialEq)]
pub enum Command {
    NewSession,
    NewSandbox,
    Home,
    Routines,
    Sandboxes,
    Templates,
    Settings,
    OpenSetting(String),
    OpenPage(crate::api::PageRef),
    ForkSandbox(String),
    RestartSandbox(String),
    DeleteSandbox(String),
    SaveTemplate(String),
    NewFromTemplate(String),
    ToggleTheme,
    SystemTheme,
    ToggleSidebar,
    Refresh,
    SignOut,
    SwitchServer(String),
    AddServer,
    RemoveServer(String),
    NextAttention,
    OpenSession(String, String),
    OpenSandbox(String),
    OpenRoutine(String),
    StartSandbox(String),
    StopSandbox(String),
    RenameSandbox(String),
    OpenTerminal(String),
    OpenDesktop(String),
    OpenDesktopInBrowser(String),
    OpenPreview(String, u16),
    RunRoutine(String),
    SwitchModel(String, String, String),
    ArchiveSession(String, String),
    RestoreSession(String, String),
    StopSession(String, String),
    DeleteSession(String, String),
    MarkAllRead,
    OpenDashboard,
    CheckForUpdates,
    RestartToUpdate,
    Quit,
}

impl Command {
    pub fn from_open_flag(value: &str) -> Option<Self> {
        let (page, target) = value.split_once(':').unwrap_or((value, ""));
        match (page, target) {
            ("home", "") => Some(Self::Home),
            ("new-session", "") => Some(Self::NewSession),
            ("sandboxes", "") => Some(Self::Sandboxes),
            ("routines", "") => Some(Self::Routines),
            ("templates", "") => Some(Self::Templates),
            ("settings", "") => Some(Self::Settings),
            ("settings", label) => Some(Self::OpenSetting(label.to_string())),
            ("sandbox", id) if !id.is_empty() => Some(Self::OpenSandbox(id.to_string())),
            ("routine", id) if !id.is_empty() => Some(Self::OpenRoutine(id.to_string())),
            ("session", ids) => ids.split_once('/').filter(|(sandbox, session)| !sandbox.is_empty() && !session.is_empty()).map(|(sandbox, session)| Self::OpenSession(sandbox.to_string(), session.to_string())),
            _ => None,
        }
    }
}

pub const SEARCHED_ONLY: &str = "Settings";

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
    search_text: Vec<String>,
    matches: Vec<(usize, Vec<usize>)>,
    selected: usize,
    scroll: UniformListScrollHandle,
    _subscription: Subscription,
}

impl EventEmitter<PaletteEvent> for Palette {}

fn normalized(text: &str) -> String {
    text.split_whitespace().collect::<Vec<_>>().join(" ").to_lowercase()
}

fn setting_named_exactly(items: &[PaletteItem], matches: &[(usize, Vec<usize>)], query: &str) -> Option<usize> {
    let wanted = normalized(query);
    if wanted.is_empty() {
        return None;
    }
    matches.iter().position(|(index, _)| items.get(*index).is_some_and(|item| item.group == SEARCHED_ONLY && normalized(&item.label) == wanted))
}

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
            _ => {}
        });
        input.read(cx).focus_handle(cx).focus(window, cx);
        let mut palette = Self {
            input,
            items,
            search_text: Vec::new(),
            matches: Vec::new(),
            selected: 0,
            scroll: UniformListScrollHandle::new(),
            _subscription: subscription,
        };
        palette.filter(cx);
        palette
    }

    pub fn items(&self) -> &[PaletteItem] {
        &self.items
    }

    pub fn set_search_text(&mut self, texts: Vec<String>, cx: &mut Context<Self>) {
        self.search_text = texts.into_iter().map(|t| t.to_lowercase()).collect();
        self.filter(cx);
    }

    fn filter(&mut self, cx: &mut Context<Self>) {
        let query = self.input.read(cx).text().to_lowercase();
        let mut scored: Vec<(i64, usize, Vec<usize>)> = self
            .items
            .iter()
            .enumerate()
            .filter_map(|(i, item)| {
                if query.is_empty() {
                    return (item.group != SEARCHED_ONLY).then(|| (0, i, Vec::new()));
                }
                let haystack = format!("{} {}", item.label, item.detail);
                fuzzy(&query, &haystack)
                    .map(|(score, positions)| {
                        let label_len = item.label.len();
                        (score, i, positions.into_iter().filter(|p| *p < label_len).collect())
                    })
                    .or_else(|| {
                        let extra = self.search_text.get(i).filter(|t| !t.is_empty())?;
                        query.split_whitespace().all(|word| extra.contains(word)).then(|| (-1000, i, Vec::new()))
                    })
            })
            .collect();
        if !query.is_empty() {
            scored.sort_by(|a, b| b.0.cmp(&a.0).then(a.1.cmp(&b.1)));
        }
        self.matches = scored.into_iter().map(|(_, i, p)| (i, p)).take(400).collect();
        self.selected = setting_named_exactly(&self.items, &self.matches, &query).unwrap_or(0);
        self.scroll.scroll_to_item(self.selected, gpui::ScrollStrategy::Nearest);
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
                        Some((*p..end, gpui::HighlightStyle { font_weight: Some(FontWeight::BOLD), ..Default::default() }))
                    })
                    .collect();
                let which = match item.group {
                    "Sandbox" => Icon::Sandbox,
                    "Session" | "Needs you" | "Archived" => Icon::Message,
                    "Routine" => Icon::Repeat,
                    "Preview" => Icon::Globe,
                    SEARCHED_ONLY => Icon::Settings,
                    _ => Icon::ChevronRight,
                };
                let (fg, sub, icon_color) = (theme.text, theme.faint, if item.group == "Needs you" { theme.warning } else { theme.muted });
                Some(div().w_full().px_2().child(
                    div()
                        .id(("palette-row", row))
                        .w_full()
                        .h(px(36.))
                        .px_2p5()
                        .flex()
                        .items_center()
                        .gap_2p5()
                        .rounded(px(8.))
                        .cursor_pointer()
                        .when(selected, |d| d.bg(theme.selected))
                        .when(!selected, |d| d.hover(|s| s.bg(theme.hover)))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.selected = row;
                            this.confirm(cx);
                        }))
                        .child(ui::icon(which, 15., icon_color))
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
                                        .max_w(px(380.))
                                        .truncate()
                                        .text_size(px(13.5))
                                        .text_color(fg)
                                        .child(gpui::StyledText::new(item.label.clone()).with_highlights(highlights)),
                                )
                                .child(div().flex_1().min_w_0().truncate().text_size(px(12.)).text_color(sub).child(item.detail.clone())),
                        )
                        .when_some(item.shortcut, |d, keys| d.child(div().flex_none().text_size(px(12.)).text_color(sub).child(ui::shortcut_label(keys)))),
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
    let mut scattered = 0usize;
    let mut runs = 0usize;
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
        let adjacent = previous.is_some_and(|p| p + 1 == at);
        if adjacent {
            score += 14;
        } else {
            runs += 1;
            if !boundary {
                scattered += 1;
            }
        }
        if at == 0 {
            score += 10;
        }
        score -= (at.saturating_sub(cursor) as i64).min(12);
        positions.push(at);
        previous = Some(at);
        cursor = at + qc.len_utf8();
    }
    let contiguous = lower.contains(query);
    if contiguous {
        score += 40;
    }
    let letters = query.chars().filter(|c| *c != ' ').count();
    if !contiguous && letters >= 3 && (scattered * 3 > letters || (runs < letters && runs * 2 > letters + 1)) {
        return None;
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
        let height = (count.min(10) as f32 * 36.).max(36.) + 12.;
        div()
            .w(px(640.))
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_2xl()
            .overflow_hidden()
            .flex()
            .flex_col()
            .child(
                div()
                    .h(px(54.))
                    .px_4()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(ui::icon(Icon::Search, 18., theme.faint))
                    .child(div().flex_1().text_size(px(17.)).line_height(px(24.)).text_color(theme.text).child(self.input.clone())),
            )
            .child(div().h(px(1.)).bg(theme.border))
            .child(if count == 0 {
                div().h(px(56.)).flex().items_center().justify_center().text_size(px(13.)).text_color(theme.faint).child("No results").into_any_element()
            } else {
                div()
                    .h(px(height))
                    .overflow_hidden()
                    .py_1p5()
                    .child(
                        uniform_list("palette", count, cx.processor(|this, range, window, cx| this.render_rows(range, window, cx)))
                            .track_scroll(&self.scroll)
                            .size_full(),
                    )
                    .into_any_element()
            })
    }
}

#[cfg(test)]
mod tests {
    use super::{Command, PaletteItem, SEARCHED_ONLY, fuzzy, setting_named_exactly};

    #[test]
    fn picks_the_setting_whose_name_is_the_search() {
        let item = |group: &'static str, label: &str| PaletteItem { label: label.to_string().into(), detail: "".into(), group, shortcut: None, command: Command::Home };
        let items = vec![item("Recent", "API tokens for the deploy"), item(SEARCHED_ONLY, "API tokens"), item(SEARCHED_ONLY, "Time zone")];
        let matches: Vec<(usize, Vec<usize>)> = vec![(0, vec![]), (1, vec![]), (2, vec![])];
        assert_eq!(setting_named_exactly(&items, &matches, "  api   Tokens "), Some(1));
        assert_eq!(setting_named_exactly(&items, &matches, "api tok"), None);
        assert_eq!(setting_named_exactly(&items, &matches, ""), None);
        assert_eq!(setting_named_exactly(&items, &matches, "API tokens for the deploy"), None);
    }

    #[test]
    fn opens_only_pages_from_the_open_flag() {
        assert_eq!(Command::from_open_flag("sandboxes"), Some(Command::Sandboxes));
        assert_eq!(Command::from_open_flag("settings:Environment"), Some(Command::OpenSetting("Environment".into())));
        assert_eq!(Command::from_open_flag("session:sb/s1"), Some(Command::OpenSession("sb".into(), "s1".into())));
        assert_eq!(Command::from_open_flag("session:sb"), None);
        assert_eq!(Command::from_open_flag("sandbox:"), None);
        assert_eq!(Command::from_open_flag("routine:rt1"), Some(Command::OpenRoutine("rt1".into())));
        assert_eq!(Command::from_open_flag("routine:"), None);
        assert_eq!(Command::from_open_flag("delete:sb"), None);
    }

    #[test]
    fn ranks_prefixes_and_words() {
        let start = fuzzy("ns", "New session").unwrap().0;
        let middle = fuzzy("ns", "Open sandbox settings").unwrap().0;
        assert!(start > middle);
        assert!(fuzzy("xyz", "New session").is_none());
    }

    #[test]
    fn drops_letters_scattered_across_unrelated_words() {
        assert!(fuzzy("ent.garden", "go to https://djulkalendern.se and solve the puzzle behind today's door").is_none());
        assert!(fuzzy("ent.garden", "sign in to ent.garden").is_some());
        assert!(fuzzy("run flow", "Run flow-abc123-routine").is_some());
        assert!(fuzzy("nus", "Nightly user study").is_some());
        assert!(fuzzy("switch", "Ent MCP server with SolvaPay claude-home").is_none());
        assert!(fuzzy("switch", "Switch this session to Opus 5.5").is_some());
        assert!(fuzzy("swi opus", "Switch this session to Opus 5.5").is_some());
    }
}
