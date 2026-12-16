use std::cell::RefCell;
use std::collections::BTreeMap;
use std::ops::Range;
use std::rc::Rc;

use gpui::{
    App, Bounds, ClipboardItem, CursorStyle, DispatchPhase, Element, ElementId, GlobalElementId, HighlightStyle, Hitbox,
    HitboxBehavior, Hsla, InspectorElementId, LayoutId, MouseButton, MouseDownEvent, MouseMoveEvent,
    MouseUpEvent, Pixels, SharedString, StyledText, Window, actions, combine_highlights,
};
use unicode_segmentation::UnicodeSegmentation;

actions!(selectable, [CopySelection]);

pub type Key = (usize, usize, usize);

#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
struct Pos {
    key: Key,
    offset: usize,
}

#[derive(Default)]
struct State {
    anchor: Option<Pos>,
    head: Option<Pos>,
    dragging: bool,
    pressed_link: Option<(Key, usize)>,
    texts: BTreeMap<Key, SharedString>,
}

thread_local! {
    static STATE: RefCell<State> = RefCell::new(State::default());
}

pub fn bind_keys(cx: &mut App) {
    cx.bind_keys([crate::ui::bind("secondary-c", CopySelection, None)]);
    cx.on_action(|_: &CopySelection, cx| {
        copy(cx);
    });
}

pub fn selected_text() -> Option<String> {
    STATE.with_borrow(|s| {
        let (start, end) = ordered(s)?;
        let mut out = String::new();
        let mut last: Option<Key> = None;
        for (key, text) in s.texts.range(start.key..=end.key) {
            let from = if *key == start.key { start.offset.min(text.len()) } else { 0 };
            let to = if *key == end.key { end.offset.min(text.len()) } else { text.len() };
            if from >= to {
                continue;
            }
            if let Some(last) = last {
                out.push_str(if last.0 == key.0 { "\n" } else { "\n\n" });
            }
            out.push_str(&text[from..to]);
            last = Some(*key);
        }
        (!out.is_empty()).then_some(out)
    })
}

pub fn copy(cx: &mut App) -> bool {
    match selected_text() {
        Some(text) => {
            cx.write_to_clipboard(ClipboardItem::new_string(text));
            true
        }
        None => false,
    }
}

pub fn has_selection() -> bool {
    STATE.with_borrow(|s| s.anchor.is_some())
}

pub fn clear() {
    STATE.with_borrow_mut(|s| {
        s.anchor = None;
        s.head = None;
        s.dragging = false;
    });
}

fn ordered(s: &State) -> Option<(Pos, Pos)> {
    let (a, h) = (s.anchor?, s.head?);
    (a != h).then(|| if a <= h { (a, h) } else { (h, a) })
}

fn selected_range(key: Key, len: usize) -> Option<Range<usize>> {
    STATE.with_borrow(|s| {
        let (start, end) = ordered(s)?;
        if key < start.key || key > end.key {
            return None;
        }
        let from = if key == start.key { start.offset.min(len) } else { 0 };
        let to = if key == end.key { end.offset.min(len) } else { len };
        (from < to).then_some(from..to)
    })
}

fn word_at(text: &str, offset: usize) -> Range<usize> {
    for (start, word) in text.split_word_bound_indices() {
        let end = start + word.len();
        if offset < end || end == text.len() {
            return start..end;
        }
    }
    offset..offset
}

pub fn find_urls(text: &str) -> Vec<Range<usize>> {
    let mut found = Vec::new();
    let mut from = 0;
    while let Some(at) = text[from..].find("http").map(|i| from + i) {
        let rest = &text[at..];
        let scheme = if rest.starts_with("https://") {
            8
        } else if rest.starts_with("http://") {
            7
        } else {
            from = at + 4;
            continue;
        };
        let boundary = at == 0 || !text[..at].chars().next_back().is_some_and(|c| c.is_alphanumeric());
        let len = rest
            .find(|c: char| c.is_whitespace() || matches!(c, '<' | '>' | '"' | '`' | '«' | '»'))
            .unwrap_or(rest.len());
        let mut url = &rest[..len];
        loop {
            let trimmed = url.trim_end_matches(['.', ',', ';', ':', '!', '?', '\'', '*', '_']);
            let trimmed = if trimmed.ends_with(')') && trimmed.matches(')').count() > trimmed.matches('(').count() {
                &trimmed[..trimmed.len() - 1]
            } else if trimmed.ends_with(']') && trimmed.matches(']').count() > trimmed.matches('[').count() {
                &trimmed[..trimmed.len() - 1]
            } else {
                trimmed
            };
            if trimmed.len() == url.len() {
                break;
            }
            url = trimmed;
        }
        if boundary && url.len() > scheme {
            found.push(at..at + url.len());
        }
        from = at + len.max(scheme);
    }
    found
}

pub fn links_in(text: &str) -> Vec<(Range<usize>, String)> {
    find_urls(text).into_iter().map(|r| (r.clone(), text[r].to_string())).collect()
}

pub type LinkHandler = Rc<dyn Fn(&str, &mut Window, &mut App)>;

pub struct SelectableText {
    id: ElementId,
    key: Key,
    text: StyledText,
    source: SharedString,
    links: Vec<(Range<usize>, String)>,
    on_link: Option<LinkHandler>,
}

impl SelectableText {
    pub fn new(
        key: Key,
        text: SharedString,
        highlights: Vec<(Range<usize>, HighlightStyle)>,
        links: Vec<(Range<usize>, String)>,
        selection: Hsla,
    ) -> Self {
        let id: ElementId = ("selectable", key.0.wrapping_mul(1_000_003).wrapping_add(key.1).wrapping_mul(4_099).wrapping_add(key.2)).into();
        let mut extra = Vec::new();
        if let Some(range) = selected_range(key, text.len()) {
            extra.push((range, HighlightStyle { background_color: Some(selection), ..Default::default() }));
        }
        let styled = if highlights.is_empty() && extra.is_empty() {
            StyledText::new(text.clone())
        } else {
            let merged: Vec<_> = combine_highlights(highlights, extra).collect();
            StyledText::new(text.clone()).with_highlights(merged)
        };
        Self { id, key, text: styled, source: text, links, on_link: None }
    }

    pub fn on_link(mut self, handler: Option<LinkHandler>) -> Self {
        self.on_link = handler;
        self
    }

    pub fn plain(key: Key, text: SharedString, link: HighlightStyle, selection: Hsla) -> Self {
        let links = links_in(&text);
        let highlights = links.iter().map(|(r, _)| (r.clone(), link)).collect();
        Self::new(key, text, highlights, links, selection)
    }
}

impl Element for SelectableText {
    type RequestLayoutState = ();
    type PrepaintState = Hitbox;

    fn id(&self) -> Option<ElementId> {
        Some(self.id.clone())
    }

    fn source_location(&self) -> Option<&'static core::panic::Location<'static>> {
        None
    }

    fn request_layout(&mut self, _: Option<&GlobalElementId>, inspector_id: Option<&InspectorElementId>, window: &mut Window, cx: &mut App) -> (LayoutId, ()) {
        self.text.request_layout(None, inspector_id, window, cx)
    }

    fn prepaint(
        &mut self,
        _: Option<&GlobalElementId>,
        inspector_id: Option<&InspectorElementId>,
        bounds: Bounds<Pixels>,
        state: &mut (),
        window: &mut Window,
        cx: &mut App,
    ) -> Hitbox {
        self.text.prepaint(None, inspector_id, bounds, state, window, cx);
        window.insert_hitbox(bounds, HitboxBehavior::Normal)
    }

    fn paint(
        &mut self,
        _: Option<&GlobalElementId>,
        inspector_id: Option<&InspectorElementId>,
        bounds: Bounds<Pixels>,
        _: &mut (),
        hitbox: &mut Hitbox,
        window: &mut Window,
        cx: &mut App,
    ) {
        let key = self.key;
        let source = self.source.clone();
        STATE.with_borrow_mut(|s| {
            s.texts.insert(key, source.clone());
        });
        let layout = self.text.layout().clone();
        let links = std::mem::take(&mut self.links);
        let on_link = self.on_link.take();
        let link_at = {
            let links = links.clone();
            move |ix: usize| links.iter().position(|(r, _)| r.contains(&ix))
        };

        let over_link = layout.index_for_position(window.mouse_position()).ok().and_then(&link_at).is_some();
        window.set_cursor_style(if over_link { CursorStyle::PointingHand } else { CursorStyle::IBeam }, hitbox);

        window.on_mouse_event(|event: &MouseDownEvent, phase, _, _| {
            if phase == DispatchPhase::Capture && event.button == MouseButton::Left {
                clear();
            }
        });
        window.on_mouse_event({
            let hitbox = hitbox.clone();
            let layout = layout.clone();
            let link_at = link_at.clone();
            let source = source.clone();
            move |event: &MouseDownEvent, phase, window, _| {
                if phase != DispatchPhase::Bubble || event.button != MouseButton::Left || !hitbox.is_hovered(window) {
                    return;
                }
                let exact = layout.index_for_position(event.position);
                let ix = exact.unwrap_or_else(|ix| ix).min(source.len());
                STATE.with_borrow_mut(|s| {
                    s.texts.clear();
                    s.texts.insert(key, source.clone());
                    s.pressed_link = exact.ok().and_then(&link_at).map(|link| (key, link));
                    let (from, to) = match event.click_count {
                        0 | 1 => (ix, ix),
                        2 => {
                            let word = word_at(&source, ix);
                            (word.start, word.end)
                        }
                        _ => (0, source.len()),
                    };
                    s.anchor = Some(Pos { key, offset: from });
                    s.head = Some(Pos { key, offset: to });
                    s.dragging = event.click_count <= 1;
                });
                window.refresh();
            }
        });
        window.on_mouse_event({
            let hitbox = hitbox.clone();
            let layout = layout.clone();
            let len = source.len();
            move |event: &MouseMoveEvent, phase, window, _| {
                if phase != DispatchPhase::Bubble || event.pressed_button != Some(MouseButton::Left) || !hitbox.is_hovered(window) {
                    return;
                }
                let ix = layout.index_for_position(event.position).unwrap_or_else(|ix| ix).min(len);
                let changed = STATE.with_borrow_mut(|s| {
                    if !s.dragging || s.anchor.is_none() {
                        return false;
                    }
                    let head = Some(Pos { key, offset: ix });
                    let changed = s.head != head;
                    s.head = head;
                    if changed {
                        s.pressed_link = None;
                    }
                    changed
                });
                if changed {
                    window.refresh();
                }
            }
        });
        window.on_mouse_event({
            let hitbox = hitbox.clone();
            let layout = layout.clone();
            move |event: &MouseUpEvent, phase, window, cx| {
                if phase != DispatchPhase::Bubble || event.button != MouseButton::Left {
                    return;
                }
                let open = STATE.with_borrow_mut(|s| {
                    s.dragging = false;
                    let pressed = s.pressed_link.filter(|pressed| pressed.0 == key)?;
                    s.pressed_link = None;
                    if !hitbox.is_hovered(window) {
                        return None;
                    }
                    let up = layout.index_for_position(event.position).ok().and_then(&link_at)?;
                    (up == pressed.1 && s.anchor == s.head).then_some(up)
                });
                if let Some(link) = open.and_then(|i| links.get(i)) {
                    clear();
                    match &on_link {
                        Some(handler) => handler(&link.1, window, cx),
                        None => cx.open_url(&link.1),
                    }
                    window.refresh();
                }
            }
        });

        self.text.paint(None, inspector_id, bounds, &mut (), &mut (), window, cx);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn urls(text: &str) -> Vec<&str> {
        find_urls(text).into_iter().map(|r| &text[r]).collect()
    }

    #[test]
    fn finds_urls_in_prose() {
        assert_eq!(urls("Open https://example.com/a?b=1."), vec!["https://example.com/a?b=1"]);
        assert_eq!(urls("(see http://x.y/z) and https://a.b/c_(d)"), vec!["http://x.y/z", "https://a.b/c_(d)"]);
        assert_eq!(urls("no link: http:// nor https"), Vec::<&str>::new());
        assert_eq!(urls("**https://bold.example/x**"), vec!["https://bold.example/x"]);
        assert_eq!(urls("xhttps://glued.example"), Vec::<&str>::new());
        assert_eq!(urls("préviews: https://ö.example/ä, next"), vec!["https://ö.example/ä"]);
    }

    #[test]
    fn selects_words() {
        assert_eq!(word_at("hello brave world", 8), 6..11);
        assert_eq!(word_at("hello", 5), 0..5);
    }
}
