use std::ops::Range;
use std::sync::atomic::{AtomicBool, Ordering};

use gpui::{
    App, AvailableSpace, Bounds, ClipboardItem, Context, CursorStyle, ElementId, ElementInputHandler,
    Entity, EntityInputHandler, EventEmitter, FocusHandle, Focusable, GlobalElementId,
    LayoutId, MouseButton, MouseDownEvent, MouseMoveEvent, MouseUpEvent, PaintQuad, Pixels, Point,
    SharedString, Style, TextRun, UTF16Selection, UnderlineStyle, Window, WrappedLine, actions, div,
    fill, point, prelude::*, px, relative, size,
};
use unicode_segmentation::UnicodeSegmentation;

use crate::theme::ActiveTheme;

type Lines = std::rc::Rc<Vec<WrappedLine>>;

static ENTER_DOWN: AtomicBool = AtomicBool::new(false);
static ENTER_PRESS_IS_FRESH: AtomicBool = AtomicBool::new(true);

pub fn watch_enter_presses(cx: &mut App) {
    cx.intercept_keystrokes(|event, _, _| {
        if event.keystroke.key == "enter" {
            let was_down = ENTER_DOWN.swap(true, Ordering::Relaxed);
            ENTER_PRESS_IS_FRESH.store(!was_down, Ordering::Relaxed);
        }
    })
    .detach();
}

pub fn enter_released() {
    ENTER_DOWN.store(false, Ordering::Relaxed);
}

fn enter_press_is_fresh() -> bool {
    ENTER_PRESS_IS_FRESH.load(Ordering::Relaxed)
}

actions!(
    text_input,
    [
        Backspace,
        Delete,
        DeleteWordLeft,
        Left,
        Right,
        Up,
        Down,
        WordLeft,
        WordRight,
        SelectLeft,
        SelectRight,
        SelectUp,
        SelectDown,
        SelectAll,
        Home,
        End,
        DocStart,
        DocEnd,
        Paste,
        Cut,
        Copy,
        Newline,
        Submit,
        SubmitInterrupt,
        Cancel,
        TabKey,
    ]
);

pub fn bind_keys(cx: &mut App) {
    let ctx = Some("TextInput");
    cx.bind_keys([
        crate::ui::bind("backspace", Backspace, ctx),
        crate::ui::bind("shift-backspace", Backspace, ctx),
        crate::ui::bind("delete", Delete, ctx),
        crate::ui::bind("alt-backspace", DeleteWordLeft, ctx),
        crate::ui::bind("ctrl-backspace", DeleteWordLeft, ctx),
        crate::ui::bind("left", Left, ctx),
        crate::ui::bind("right", Right, ctx),
        crate::ui::bind("up", Up, ctx),
        crate::ui::bind("down", Down, ctx),
        crate::ui::bind("alt-left", WordLeft, ctx),
        crate::ui::bind("alt-right", WordRight, ctx),
        crate::ui::bind("ctrl-left", WordLeft, ctx),
        crate::ui::bind("ctrl-right", WordRight, ctx),
        crate::ui::bind("shift-left", SelectLeft, ctx),
        crate::ui::bind("shift-right", SelectRight, ctx),
        crate::ui::bind("shift-up", SelectUp, ctx),
        crate::ui::bind("shift-down", SelectDown, ctx),
        crate::ui::bind("secondary-a", SelectAll, ctx),
        crate::ui::bind("home", Home, ctx),
        crate::ui::bind("end", End, ctx),
        crate::ui::bind("cmd-left", Home, ctx),
        crate::ui::bind("cmd-right", End, ctx),
        crate::ui::bind("secondary-home", DocStart, ctx),
        crate::ui::bind("secondary-end", DocEnd, ctx),
        crate::ui::bind("cmd-up", DocStart, ctx),
        crate::ui::bind("cmd-down", DocEnd, ctx),
        crate::ui::bind("secondary-v", Paste, ctx),
        crate::ui::bind("shift-insert", Paste, ctx),
        crate::ui::bind("secondary-c", Copy, ctx),
        crate::ui::bind("secondary-x", Cut, ctx),
        crate::ui::bind("shift-enter", Newline, ctx),
        crate::ui::bind("alt-enter", Newline, ctx),
        crate::ui::bind("enter", Submit, ctx),
        crate::ui::bind("secondary-enter", SubmitInterrupt, ctx),
        crate::ui::bind("tab", TabKey, Some("TakesTab")),
        crate::ui::bind("escape", Cancel, ctx),
    ]);
}

pub enum InputEvent {
    Changed,
    Submit,
    SubmitInterrupt,
    Cancel,
    Up,
    Down,
    Tab,
    Pasted(Pasted),
}

pub enum Pasted {
    Image(gpui::Image),
    Paths(Vec<std::path::PathBuf>),
}

pub struct TextInput {
    focus_handle: FocusHandle,
    content: String,
    placeholder: SharedString,
    selected_range: Range<usize>,
    selection_reversed: bool,
    marked_range: Option<Range<usize>>,
    last_lines: Lines,
    last_bounds: Option<Bounds<Pixels>>,
    last_line_height: Pixels,
    is_selecting: bool,
    multiline: bool,
    max_lines: usize,
    masked: bool,
    takes_files: bool,
    takes_tab: bool,
    _option_characters: Option<gpui::Subscription>,
}

impl EventEmitter<InputEvent> for TextInput {}

use unicode_properties::{GeneralCategoryGroup, UnicodeGeneralCategory};

pub fn option_typed_character(keystroke: &gpui::Keystroke) -> Option<String> {
    let modifiers = &keystroke.modifiers;
    if !modifiers.alt || modifiers.control || modifiers.platform || modifiers.function {
        return None;
    }
    let text = keystroke.key_char.as_ref()?;
    let mut chars = text.chars();
    let character = chars.next()?;
    if chars.next().is_some() || character.is_control() || character.is_whitespace() || character.is_ascii_alphanumeric() {
        return None;
    }
    // Option+J, K and / keep quick switch on the symbols nobody writes (∆, ˚, ÷), as the dashboard does.
    let quick_switch_key = matches!(keystroke.key.as_str(), "j" | "k" | "/");
    if quick_switch_key && character.general_category_group() == GeneralCategoryGroup::Symbol {
        return None;
    }
    Some(text.clone())
}

fn watch_option_characters(cx: &mut Context<TextInput>) -> Option<gpui::Subscription> {
    if !cfg!(target_os = "macos") {
        return None;
    }
    let input = cx.weak_entity();
    Some(cx.intercept_keystrokes(move |event, window, cx| {
        let Some(text) = option_typed_character(&event.keystroke) else { return };
        input
            .update(cx, |input, cx| {
                if input.marked_range.is_none() && input.focus_handle.is_focused(window) {
                    input.replace_text_in_range(None, &text, window, cx);
                    cx.stop_propagation();
                }
            })
            .ok();
    }))
}

impl TextInput {
    pub fn new(cx: &mut Context<Self>, placeholder: impl Into<SharedString>) -> Self {
        Self {
            focus_handle: cx.focus_handle(),
            content: String::new(),
            placeholder: placeholder.into(),
            selected_range: 0..0,
            selection_reversed: false,
            marked_range: None,
            last_lines: Default::default(),
            last_bounds: None,
            last_line_height: px(20.),
            is_selecting: false,
            multiline: false,
            max_lines: 1,
            masked: false,
            takes_files: false,
            takes_tab: false,
            _option_characters: watch_option_characters(cx),
        }
    }

    pub fn masked(mut self) -> Self {
        self.masked = true;
        self
    }

    pub fn takes_files(mut self) -> Self {
        self.takes_files = true;
        self
    }

    pub fn set_takes_tab(&mut self, takes_tab: bool) {
        self.takes_tab = takes_tab;
    }

    pub fn multiline(mut self, max_lines: usize) -> Self {
        self.multiline = true;
        self.max_lines = max_lines.max(1);
        self
    }

    pub fn set_placeholder(&mut self, placeholder: impl Into<SharedString>, cx: &mut Context<Self>) {
        let placeholder = placeholder.into();
        if self.placeholder != placeholder {
            self.placeholder = placeholder;
            cx.notify();
        }
    }

    pub fn text(&self) -> &str {
        &self.content
    }

    pub fn set_text(&mut self, text: impl Into<String>, cx: &mut Context<Self>) {
        self.content = text.into();
        if !self.multiline {
            self.content = self.content.replace('\n', " ");
        }
        let end = self.content.len();
        self.selected_range = end..end;
        self.selection_reversed = false;
        self.marked_range = None;
        cx.emit(InputEvent::Changed);
        cx.notify();
    }


    pub fn name_in_place(&mut self, cx: &mut Context<Self>) {
        let lower = crate::parts::typed_name(&self.content);
        if lower == self.content {
            return;
        }
        let keeps_offsets = lower.len() == self.content.len();
        let selection = self.selected_range.clone();
        let reversed = self.selection_reversed;
        self.set_text(lower, cx);
        if keeps_offsets {
            self.selected_range = selection;
            self.selection_reversed = reversed;
        }
    }

    pub fn select_all_text(&mut self, cx: &mut Context<Self>) {
        self.selected_range = 0..self.content.len();
        self.selection_reversed = false;
        cx.notify();
    }

    fn left(&mut self, _: &Left, _: &mut Window, cx: &mut Context<Self>) {
        if self.selected_range.is_empty() {
            self.move_to(self.previous_boundary(self.cursor_offset()), cx);
        } else {
            self.move_to(self.selected_range.start, cx)
        }
    }

    fn right(&mut self, _: &Right, _: &mut Window, cx: &mut Context<Self>) {
        if self.selected_range.is_empty() {
            self.move_to(self.next_boundary(self.selected_range.end), cx);
        } else {
            self.move_to(self.selected_range.end, cx)
        }
    }

    fn up(&mut self, _: &Up, _: &mut Window, cx: &mut Context<Self>) {
        match self.vertical_target(-1.) {
            Some(target) => self.move_to(target, cx),
            None => cx.emit(InputEvent::Up),
        }
    }

    fn down(&mut self, _: &Down, _: &mut Window, cx: &mut Context<Self>) {
        match self.vertical_target(1.) {
            Some(target) => self.move_to(target, cx),
            None => cx.emit(InputEvent::Down),
        }
    }

    fn select_up(&mut self, _: &SelectUp, _: &mut Window, cx: &mut Context<Self>) {
        let target = self.vertical_target(-1.).unwrap_or(0);
        self.select_to(target, cx);
    }

    fn select_down(&mut self, _: &SelectDown, _: &mut Window, cx: &mut Context<Self>) {
        let target = self.vertical_target(1.).unwrap_or(self.content.len());
        self.select_to(target, cx);
    }

    fn word_left(&mut self, _: &WordLeft, _: &mut Window, cx: &mut Context<Self>) {
        self.move_to(self.previous_word(self.cursor_offset()), cx);
    }

    fn word_right(&mut self, _: &WordRight, _: &mut Window, cx: &mut Context<Self>) {
        self.move_to(self.next_word(self.cursor_offset()), cx);
    }

    fn select_left(&mut self, _: &SelectLeft, _: &mut Window, cx: &mut Context<Self>) {
        self.select_to(self.previous_boundary(self.cursor_offset()), cx);
    }

    fn select_right(&mut self, _: &SelectRight, _: &mut Window, cx: &mut Context<Self>) {
        self.select_to(self.next_boundary(self.cursor_offset()), cx);
    }

    fn select_all(&mut self, _: &SelectAll, _: &mut Window, cx: &mut Context<Self>) {
        self.select_all_text(cx);
    }

    fn home(&mut self, _: &Home, _: &mut Window, cx: &mut Context<Self>) {
        let cursor = self.cursor_offset();
        let start = self.content[..cursor].rfind('\n').map(|i| i + 1).unwrap_or(0);
        self.move_to(start, cx);
    }

    fn end(&mut self, _: &End, _: &mut Window, cx: &mut Context<Self>) {
        let cursor = self.cursor_offset();
        let end = self.content[cursor..]
            .find('\n')
            .map(|i| cursor + i)
            .unwrap_or(self.content.len());
        self.move_to(end, cx);
    }

    fn doc_start(&mut self, _: &DocStart, _: &mut Window, cx: &mut Context<Self>) {
        self.move_to(0, cx);
    }

    fn doc_end(&mut self, _: &DocEnd, _: &mut Window, cx: &mut Context<Self>) {
        self.move_to(self.content.len(), cx);
    }

    fn backspace(&mut self, _: &Backspace, window: &mut Window, cx: &mut Context<Self>) {
        if self.selected_range.is_empty() {
            let previous = self.previous_boundary(self.cursor_offset());
            if previous == self.cursor_offset() {
                return;
            }
            self.select_to(previous, cx)
        }
        self.replace_text_in_range(None, "", window, cx)
    }

    fn delete_word_left(&mut self, _: &DeleteWordLeft, window: &mut Window, cx: &mut Context<Self>) {
        if self.selected_range.is_empty() {
            let previous = self.previous_word(self.cursor_offset());
            self.select_to(previous, cx)
        }
        self.replace_text_in_range(None, "", window, cx)
    }

    fn delete(&mut self, _: &Delete, window: &mut Window, cx: &mut Context<Self>) {
        if self.selected_range.is_empty() {
            let next = self.next_boundary(self.cursor_offset());
            if next == self.cursor_offset() {
                return;
            }
            self.select_to(next, cx)
        }
        self.replace_text_in_range(None, "", window, cx)
    }

    fn newline(&mut self, _: &Newline, window: &mut Window, cx: &mut Context<Self>) {
        if self.multiline {
            self.replace_text_in_range(None, "\n", window, cx);
        }
    }

    fn submit(&mut self, _: &Submit, _: &mut Window, cx: &mut Context<Self>) {
        if !enter_press_is_fresh() {
            return;
        }
        cx.emit(InputEvent::Submit);
    }

    fn cancel(&mut self, _: &Cancel, _: &mut Window, cx: &mut Context<Self>) {
        cx.emit(InputEvent::Cancel);
    }

    fn submit_interrupt(&mut self, _: &SubmitInterrupt, _: &mut Window, cx: &mut Context<Self>) {
        if !enter_press_is_fresh() {
            return;
        }
        cx.emit(if self.multiline { InputEvent::SubmitInterrupt } else { InputEvent::Submit });
    }

    fn tab_key(&mut self, _: &TabKey, _: &mut Window, cx: &mut Context<Self>) {
        if self.takes_tab {
            cx.emit(InputEvent::Tab);
        }
    }

    fn pasted_files(&self, item: &ClipboardItem) -> Option<Pasted> {
        if !self.takes_files {
            return None;
        }
        let mut paths = Vec::new();
        for entry in item.entries() {
            match entry {
                gpui::ClipboardEntry::Image(image) => return Some(Pasted::Image(image.clone())),
                gpui::ClipboardEntry::ExternalPaths(external) => paths.extend(external.paths().iter().cloned()),
                gpui::ClipboardEntry::String(_) => {}
            }
        }
        if paths.is_empty() {
            let text = item.text().unwrap_or_default();
            let lines: Vec<&str> = text.lines().map(str::trim).filter(|l| !l.is_empty()).collect();
            if !lines.is_empty() && lines.iter().all(|l| l.starts_with("file://")) {
                paths = lines.iter().map(|l| std::path::PathBuf::from(percent_decode(&l["file://".len()..]))).filter(|p| p.is_file()).collect();
            }
        }
        (!paths.is_empty()).then_some(Pasted::Paths(paths))
    }

    fn paste(&mut self, _: &Paste, window: &mut Window, cx: &mut Context<Self>) {
        let item = cx.read_from_clipboard();
        if let Some(files) = item.as_ref().and_then(|item| self.pasted_files(item)) {
            cx.emit(InputEvent::Pasted(files));
            return;
        }
        if let Some(text) = item.and_then(|item| item.text()) {
            let text = if self.multiline {
                text.replace("\r\n", "\n")
            } else {
                text.replace(['\r', '\n'], " ")
            };
            self.replace_text_in_range(None, &text, window, cx);
        }
    }

    fn copy(&mut self, _: &Copy, _: &mut Window, cx: &mut Context<Self>) {
        if self.selected_range.is_empty() {
            crate::selectable::copy(cx);
        } else if !self.masked {
            cx.write_to_clipboard(ClipboardItem::new_string(
                self.content[self.selected_range.clone()].to_string(),
            ));
        }
    }

    fn cut(&mut self, _: &Cut, window: &mut Window, cx: &mut Context<Self>) {
        if !self.selected_range.is_empty() && !self.masked {
            cx.write_to_clipboard(ClipboardItem::new_string(
                self.content[self.selected_range.clone()].to_string(),
            ));
            self.replace_text_in_range(None, "", window, cx)
        }
    }

    fn on_mouse_down(&mut self, event: &MouseDownEvent, window: &mut Window, cx: &mut Context<Self>) {
        self.is_selecting = true;
        window.focus(&self.focus_handle, cx);
        let index = self.index_for_position(event.position);
        if event.click_count >= 2 {
            let (start, end) = self.word_range(index);
            self.selected_range = start..end;
            self.selection_reversed = false;
            cx.notify();
        } else if event.modifiers.shift {
            self.select_to(index, cx);
        } else {
            self.move_to(index, cx)
        }
    }

    fn on_mouse_up(&mut self, _: &MouseUpEvent, _: &mut Window, _: &mut Context<Self>) {
        self.is_selecting = false;
    }

    fn on_mouse_move(&mut self, event: &MouseMoveEvent, _: &mut Window, cx: &mut Context<Self>) {
        if self.is_selecting {
            self.select_to(self.index_for_position(event.position), cx);
        }
    }

    fn move_to(&mut self, offset: usize, cx: &mut Context<Self>) {
        self.selected_range = offset..offset;
        self.selection_reversed = false;
        cx.notify()
    }

    fn cursor_offset(&self) -> usize {
        if self.selection_reversed {
            self.selected_range.start
        } else {
            self.selected_range.end
        }
    }

    fn line_starts(&self) -> Vec<usize> {
        let mut starts = vec![0];
        for (index, ch) in self.content.char_indices() {
            if ch == '\n' {
                starts.push(index + 1);
            }
        }
        starts
    }

    fn position_for_offset(&self, offset: usize) -> Option<Point<Pixels>> {
        let starts = self.line_starts();
        let line_ix = starts.partition_point(|start| *start <= offset).saturating_sub(1);
        let mut y = px(0.);
        for line in self.last_lines.iter().take(line_ix) {
            y += line.size(self.last_line_height).height.max(self.last_line_height);
        }
        let line = self.last_lines.get(line_ix)?;
        let local = line.position_for_index(offset - starts[line_ix], self.last_line_height)?;
        Some(point(local.x, local.y + y))
    }

    fn offset_for_local_position(&self, position: Point<Pixels>) -> usize {
        if self.content.is_empty() || self.last_lines.is_empty() {
            return 0;
        }
        let starts = self.line_starts();
        let mut top = px(0.);
        for (line_ix, line) in self.last_lines.iter().enumerate() {
            let height = line.size(self.last_line_height).height.max(self.last_line_height);
            let last = line_ix + 1 == self.last_lines.len();
            if position.y < top + height || last {
                let local = point(position.x.max(px(0.)), (position.y - top).max(px(0.)).min(height - px(1.)));
                let index = match line.closest_index_for_position(local, self.last_line_height) {
                    Ok(index) | Err(index) => index,
                };
                return (starts.get(line_ix).copied().unwrap_or(0) + index).min(self.content.len());
            }
            top += height;
        }
        self.content.len()
    }

    fn index_for_position(&self, position: Point<Pixels>) -> usize {
        let Some(bounds) = self.last_bounds else {
            return 0;
        };
        if position.y < bounds.top() && !self.multiline {
            return 0;
        }
        self.offset_for_local_position(point(position.x - bounds.left(), position.y - bounds.top()))
    }

    fn vertical_target(&self, direction: f32) -> Option<usize> {
        if !self.multiline {
            return None;
        }
        let position = self.position_for_offset(self.cursor_offset())?;
        let target_y = position.y + self.last_line_height * direction + self.last_line_height / 2.;
        let total: Pixels = self
            .last_lines
            .iter()
            .map(|l| l.size(self.last_line_height).height.max(self.last_line_height))
            .fold(px(0.), |a, b| a + b);
        if target_y < px(0.) || target_y >= total {
            return None;
        }
        Some(self.offset_for_local_position(point(position.x, target_y)))
    }

    fn select_to(&mut self, offset: usize, cx: &mut Context<Self>) {
        if self.selection_reversed {
            self.selected_range.start = offset
        } else {
            self.selected_range.end = offset
        };
        if self.selected_range.end < self.selected_range.start {
            self.selection_reversed = !self.selection_reversed;
            self.selected_range = self.selected_range.end..self.selected_range.start;
        }
        cx.notify()
    }

    fn word_range(&self, offset: usize) -> (usize, usize) {
        for (start, word) in self.content.split_word_bound_indices() {
            if offset >= start && offset <= start + word.len() && !word.trim().is_empty() {
                return (start, start + word.len());
            }
        }
        (offset, offset)
    }

    fn previous_word(&self, offset: usize) -> usize {
        self.content
            .split_word_bound_indices()
            .rev()
            .find(|(start, word)| *start < offset && !word.trim().is_empty())
            .map(|(start, _)| start)
            .unwrap_or(0)
    }

    fn next_word(&self, offset: usize) -> usize {
        self.content
            .split_word_bound_indices()
            .find(|(start, word)| start + word.len() > offset && !word.trim().is_empty())
            .map(|(start, word)| start + word.len())
            .unwrap_or(self.content.len())
    }

    fn offset_from_utf16(&self, offset: usize) -> usize {
        let mut utf8_offset = 0;
        let mut utf16_count = 0;
        for ch in self.content.chars() {
            if utf16_count >= offset {
                break;
            }
            utf16_count += ch.len_utf16();
            utf8_offset += ch.len_utf8();
        }
        utf8_offset
    }

    fn offset_to_utf16(&self, offset: usize) -> usize {
        let mut utf16_offset = 0;
        let mut utf8_count = 0;
        for ch in self.content.chars() {
            if utf8_count >= offset {
                break;
            }
            utf8_count += ch.len_utf8();
            utf16_offset += ch.len_utf16();
        }
        utf16_offset
    }

    fn range_to_utf16(&self, range: &Range<usize>) -> Range<usize> {
        self.offset_to_utf16(range.start)..self.offset_to_utf16(range.end)
    }

    fn range_from_utf16(&self, range_utf16: &Range<usize>) -> Range<usize> {
        self.offset_from_utf16(range_utf16.start)..self.offset_from_utf16(range_utf16.end)
    }

    fn previous_boundary(&self, offset: usize) -> usize {
        self.content
            .grapheme_indices(true)
            .rev()
            .find_map(|(idx, _)| (idx < offset).then_some(idx))
            .unwrap_or(0)
    }

    fn next_boundary(&self, offset: usize) -> usize {
        self.content
            .grapheme_indices(true)
            .find_map(|(idx, _)| (idx > offset).then_some(idx))
            .unwrap_or(self.content.len())
    }
}

impl EntityInputHandler for TextInput {
    fn text_for_range(
        &mut self,
        range_utf16: Range<usize>,
        actual_range: &mut Option<Range<usize>>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<String> {
        let range = self.range_from_utf16(&range_utf16);
        actual_range.replace(self.range_to_utf16(&range));
        Some(self.content[range].to_string())
    }

    fn selected_text_range(
        &mut self,
        _: bool,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<UTF16Selection> {
        Some(UTF16Selection {
            range: self.range_to_utf16(&self.selected_range),
            reversed: self.selection_reversed,
        })
    }

    fn marked_text_range(&self, _: &mut Window, _: &mut Context<Self>) -> Option<Range<usize>> {
        self.marked_range.as_ref().map(|range| self.range_to_utf16(range))
    }

    fn unmark_text(&mut self, _: &mut Window, cx: &mut Context<Self>) {
        self.marked_range = None;
        cx.notify();
    }

    fn replace_text_in_range(
        &mut self,
        range_utf16: Option<Range<usize>>,
        new_text: &str,
        _: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let range = range_utf16
            .as_ref()
            .map(|range_utf16| self.range_from_utf16(range_utf16))
            .or(self.marked_range.clone())
            .unwrap_or(self.selected_range.clone());
        let new_text = if self.multiline {
            new_text.to_string()
        } else {
            new_text.replace('\n', " ")
        };
        self.content = format!("{}{}{}", &self.content[..range.start], new_text, &self.content[range.end..]);
        self.selected_range = range.start + new_text.len()..range.start + new_text.len();
        self.selection_reversed = false;
        self.marked_range.take();
        cx.emit(InputEvent::Changed);
        cx.notify();
    }

    fn replace_and_mark_text_in_range(
        &mut self,
        range_utf16: Option<Range<usize>>,
        new_text: &str,
        new_selected_range_utf16: Option<Range<usize>>,
        _: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let range = range_utf16
            .as_ref()
            .map(|range_utf16| self.range_from_utf16(range_utf16))
            .or(self.marked_range.clone())
            .unwrap_or(self.selected_range.clone());
        self.content = format!("{}{}{}", &self.content[..range.start], new_text, &self.content[range.end..]);
        self.marked_range = (!new_text.is_empty()).then(|| range.start..range.start + new_text.len());
        let insertion_start = self.offset_to_utf16(range.start);
        let inserted_length = new_text.encode_utf16().count();
        self.selected_range = new_selected_range_utf16
            .map(|selected| {
                self.range_from_utf16(
                    &(insertion_start + selected.start.min(inserted_length)
                        ..insertion_start + selected.end.min(inserted_length)),
                )
            })
            .unwrap_or_else(|| range.start + new_text.len()..range.start + new_text.len());
        self.selection_reversed = false;
        cx.emit(InputEvent::Changed);
        cx.notify();
    }

    fn bounds_for_range(
        &mut self,
        range_utf16: Range<usize>,
        bounds: Bounds<Pixels>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<Bounds<Pixels>> {
        let range = self.range_from_utf16(&range_utf16);
        let start = self.position_for_offset(range.start)?;
        let end = self.position_for_offset(range.end).unwrap_or(start);
        Some(Bounds::from_corners(
            point(bounds.left() + start.x, bounds.top() + start.y),
            point(bounds.left() + end.x.max(start.x + px(1.)), bounds.top() + end.y + self.last_line_height),
        ))
    }

    fn character_index_for_point(
        &mut self,
        point: Point<Pixels>,
        _: &mut Window,
        _: &mut Context<Self>,
    ) -> Option<usize> {
        let bounds = self.last_bounds?;
        let local = gpui::point(point.x - bounds.left(), point.y - bounds.top());
        Some(self.offset_to_utf16(self.offset_for_local_position(local)))
    }
}

struct TextElement {
    input: Entity<TextInput>,
}

struct Prepaint {
    lines: Lines,
    line_height: Pixels,
    cursor: Option<PaintQuad>,
    selections: Vec<PaintQuad>,
}

fn shape(
    text: &SharedString,
    runs: &[TextRun],
    font_size: Pixels,
    width: Option<Pixels>,
    window: &mut Window,
) -> Lines {
    window
        .text_system()
        .shape_text(text.clone(), font_size, runs, width, None)
        .map(|lines| std::rc::Rc::new(lines.into_iter().collect()))
        .unwrap_or_default()
}

impl TextElement {
    fn display(&self, cx: &App) -> (SharedString, bool) {
        let input = self.input.read(cx);
        if input.content.is_empty() {
            (input.placeholder.clone(), true)
        } else if input.masked {
            ("•".repeat(input.content.chars().count()).into(), false)
        } else {
            (SharedString::from(input.content.clone()), false)
        }
    }

    fn runs(&self, text: &SharedString, placeholder: bool, window: &Window, cx: &App) -> Vec<TextRun> {
        let input = self.input.read(cx);
        let style = window.text_style();
        let color = if placeholder { cx.theme().faint } else { style.color };
        let run = TextRun {
            len: text.len(),
            font: style.font(),
            color,
            background_color: None,
            underline: None,
            strikethrough: None,
        };
        match input.marked_range.as_ref() {
            Some(marked) if !placeholder => vec![
                TextRun { len: marked.start, ..run.clone() },
                TextRun {
                    len: marked.end - marked.start,
                    underline: Some(UnderlineStyle {
                        color: Some(run.color),
                        thickness: px(1.0),
                        wavy: false,
                    }),
                    ..run.clone()
                },
                TextRun { len: text.len() - marked.end, ..run },
            ]
            .into_iter()
            .filter(|run| run.len > 0)
            .collect(),
            _ => vec![run],
        }
    }
}

impl Element for TextElement {
    type RequestLayoutState = ();
    type PrepaintState = Prepaint;

    fn id(&self) -> Option<ElementId> {
        None
    }

    fn source_location(&self) -> Option<&'static core::panic::Location<'static>> {
        None
    }

    fn request_layout(
        &mut self,
        _: Option<&GlobalElementId>,
        _: Option<&gpui::InspectorElementId>,
        window: &mut Window,
        cx: &mut App,
    ) -> (LayoutId, ()) {
        let mut style = Style::default();
        style.size.width = relative(1.).into();
        let (text, placeholder) = self.display(cx);
        let runs = self.runs(&text, placeholder, window, cx);
        let font_size = window.text_style().font_size.to_pixels(window.rem_size());
        let line_height = window.line_height();
        let multiline = self.input.read(cx).multiline;
        let max_lines = self.input.read(cx).max_lines;
        let layout = window.request_measured_layout(style, move |known, available, window, _| {
            let width = known.width.or(match available.width {
                AvailableSpace::Definite(width) => Some(width),
                _ => None,
            });
            let lines = if multiline {
                shape(&text, &runs, font_size, width, window)
                    .iter()
                    .map(|l| ((l.size(line_height).height / line_height).round() as usize).max(1))
                    .sum::<usize>()
            } else {
                1
            };
            size(width.unwrap_or(px(100.)), line_height * lines.clamp(1, max_lines) as f32)
        });
        (layout, ())
    }

    fn prepaint(
        &mut self,
        _: Option<&GlobalElementId>,
        _: Option<&gpui::InspectorElementId>,
        bounds: Bounds<Pixels>,
        _: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) -> Prepaint {
        let (text, placeholder) = self.display(cx);
        let runs = self.runs(&text, placeholder, window, cx);
        let font_size = window.text_style().font_size.to_pixels(window.rem_size());
        let line_height = window.line_height();
        let multiline = self.input.read(cx).multiline;
        let lines = shape(&text, &runs, font_size, multiline.then_some(bounds.size.width), window);
        let accent = cx.theme().accent;
        let selection_color = cx.theme().accent_soft;
        let selection = self.input.read(cx).selected_range.clone();
        let cursor_offset = self.input.read(cx).cursor_offset();
        let mut prepaint = Prepaint {
            lines: Default::default(),
            line_height,
            cursor: None,
            selections: Vec::new(),
        };
        self.input.update(cx, |input, _| {
            input.last_lines = if placeholder { Default::default() } else { lines.clone() };
            input.last_line_height = line_height;
            input.last_bounds = Some(bounds);
        });
        let input = self.input.read(cx);
        if placeholder || selection.is_empty() {
            let position = if placeholder {
                Some(point(px(0.), px(0.)))
            } else {
                input.position_for_offset(cursor_offset)
            };
            if let Some(position) = position {
                prepaint.cursor = Some(fill(
                    Bounds::new(
                        point(bounds.left() + position.x, bounds.top() + position.y + px(2.)),
                        size(px(1.5), line_height - px(4.)),
                    ),
                    accent,
                ));
            }
        } else {
            let start = input.position_for_offset(selection.start);
            let end = input.position_for_offset(selection.end);
            if let (Some(start), Some(end)) = (start, end) {
                let mut y = start.y;
                while y <= end.y {
                    let left = if y == start.y { start.x } else { px(0.) };
                    let right = if y == end.y { end.x } else { bounds.size.width };
                    prepaint.selections.push(fill(
                        Bounds::from_corners(
                            point(bounds.left() + left, bounds.top() + y),
                            point(bounds.left() + right.max(left + px(4.)), bounds.top() + y + line_height),
                        ),
                        selection_color,
                    ));
                    y += line_height;
                }
            }
        }
        prepaint.lines = lines;
        prepaint
    }

    fn paint(
        &mut self,
        _: Option<&GlobalElementId>,
        _: Option<&gpui::InspectorElementId>,
        bounds: Bounds<Pixels>,
        _: &mut (),
        prepaint: &mut Prepaint,
        window: &mut Window,
        cx: &mut App,
    ) {
        let focus_handle = self.input.read(cx).focus_handle.clone();
        window.handle_input(&focus_handle, ElementInputHandler::new(bounds, self.input.clone()), cx);
        for selection in prepaint.selections.drain(..) {
            window.paint_quad(selection);
        }
        let mut origin = bounds.origin;
        for line in prepaint.lines.iter() {
            let _ = line.paint(origin, prepaint.line_height, gpui::TextAlign::Left, None, window, cx);
            origin.y += line.size(prepaint.line_height).height.max(prepaint.line_height);
        }
        if focus_handle.is_focused(window)
            && let Some(cursor) = prepaint.cursor.take()
        {
            window.paint_quad(cursor);
        }
    }
}

impl Render for TextInput {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .key_context(if self.takes_tab { "TextInput TakesTab" } else { "TextInput" })
            .track_focus(&self.focus_handle(cx))
            .cursor(CursorStyle::IBeam)
            .on_action(cx.listener(Self::backspace))
            .on_action(cx.listener(Self::delete))
            .on_action(cx.listener(Self::delete_word_left))
            .on_action(cx.listener(Self::left))
            .on_action(cx.listener(Self::right))
            .on_action(cx.listener(Self::up))
            .on_action(cx.listener(Self::down))
            .on_action(cx.listener(Self::word_left))
            .on_action(cx.listener(Self::word_right))
            .on_action(cx.listener(Self::select_left))
            .on_action(cx.listener(Self::select_right))
            .on_action(cx.listener(Self::select_up))
            .on_action(cx.listener(Self::select_down))
            .on_action(cx.listener(Self::select_all))
            .on_action(cx.listener(Self::home))
            .on_action(cx.listener(Self::end))
            .on_action(cx.listener(Self::doc_start))
            .on_action(cx.listener(Self::doc_end))
            .on_action(cx.listener(Self::paste))
            .on_action(cx.listener(Self::cut))
            .on_action(cx.listener(Self::copy))
            .on_action(cx.listener(Self::newline))
            .on_action(cx.listener(Self::submit))
            .on_action(cx.listener(Self::cancel))
            .on_action(cx.listener(Self::submit_interrupt))
            .on_action(cx.listener(Self::tab_key))
            .on_mouse_down(MouseButton::Left, cx.listener(Self::on_mouse_down))
            .on_mouse_up(MouseButton::Left, cx.listener(Self::on_mouse_up))
            .on_mouse_up_out(MouseButton::Left, cx.listener(Self::on_mouse_up))
            .on_mouse_move(cx.listener(Self::on_mouse_move))
            .w_full()
            .child(TextElement { input: cx.entity() })
    }
}

impl Focusable for TextInput {
    fn focus_handle(&self, _: &App) -> FocusHandle {
        self.focus_handle.clone()
    }
}

fn percent_decode(text: &str) -> String {
    let bytes = text.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut at = 0;
    while at < bytes.len() {
        if bytes[at] == b'%' && at + 2 < bytes.len() {
            let hex = |b: u8| (b as char).to_digit(16);
            if let (Some(high), Some(low)) = (hex(bytes[at + 1]), hex(bytes[at + 2])) {
                let value = (high * 16 + low) as u8;
                out.push(value);
                at += 3;
                continue;
            }
        }
        out.push(bytes[at]);
        at += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

#[cfg(test)]
mod option_character_tests {
    use super::option_typed_character;

    #[test]
    fn option_types_layout_characters_but_not_letters_or_digits() {
        fn typed(text: &'static str) -> Option<String> {
            option_typed_character(&gpui::Keystroke::parse(text).unwrap())
        }
        fn with_char(text: &'static str, key_char: &str) -> Option<String> {
            let mut keystroke = gpui::Keystroke::parse(text).unwrap();
            keystroke.key_char = Some(key_char.into());
            option_typed_character(&keystroke)
        }
        assert_eq!(with_char("alt-2", "@").as_deref(), Some("@"));
        assert_eq!(with_char("alt-8", "[").as_deref(), Some("["));
        assert_eq!(with_char("alt-j", "j"), None);
        assert_eq!(with_char("alt-1", "¡").as_deref(), Some("¡"));
        assert_eq!(with_char("alt-3", "£").as_deref(), Some("£"));
        assert_eq!(with_char("alt-c", "ç").as_deref(), Some("ç"));
        assert_eq!(with_char("alt-a", "å").as_deref(), Some("å"));
        assert_eq!(with_char("alt-s", "ß").as_deref(), Some("ß"));
        assert_eq!(with_char("alt-2", "™").as_deref(), Some("™"));
        assert_eq!(with_char("alt-/", "–").as_deref(), Some("–"));
        assert_eq!(with_char("alt-j", "∆"), None);
        assert_eq!(with_char("alt-k", "˚"), None);
        assert_eq!(with_char("alt-/", "÷"), None);
        assert_eq!(with_char("alt-3", "3"), None);
        assert_eq!(with_char("cmd-alt-2", "@"), None);
        assert_eq!(typed("2"), None);
    }
}
