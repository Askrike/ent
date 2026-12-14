use gpui::{
    AnyElement, App, ClickEvent, ElementId, FontWeight, Hsla, IntoElement, ParentElement, RenderOnce,
    SharedString, Styled, Window, div, prelude::*, px,
};

use crate::theme::{ActiveTheme, MONO_FONT};

#[derive(Clone, Copy, PartialEq)]
pub enum Variant {
    Primary,
    Secondary,
    Ghost,
}

type ClickHandler = Box<dyn Fn(&ClickEvent, &mut Window, &mut App) + 'static>;

#[derive(IntoElement)]
pub struct Button {
    id: ElementId,
    label: SharedString,
    variant: Variant,
    shortcut: Option<SharedString>,
    disabled: bool,
    small: bool,
    on_click: Option<ClickHandler>,
}

pub fn button(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Button {
    Button {
        id: id.into(),
        label: label.into(),
        variant: Variant::Secondary,
        shortcut: None,
        disabled: false,
        small: false,
        on_click: None,
    }
}

impl Button {
    pub fn variant(mut self, variant: Variant) -> Self {
        self.variant = variant;
        self
    }

    pub fn primary(self) -> Self {
        self.variant(Variant::Primary)
    }

    pub fn ghost(self) -> Self {
        self.variant(Variant::Ghost)
    }

    pub fn small(mut self) -> Self {
        self.small = true;
        self
    }

    pub fn shortcut(mut self, keys: &str) -> Self {
        self.shortcut = Some(shortcut_label(keys).into());
        self
    }

    pub fn disabled(mut self, disabled: bool) -> Self {
        self.disabled = disabled;
        self
    }

    pub fn on_click(mut self, handler: impl Fn(&ClickEvent, &mut Window, &mut App) + 'static) -> Self {
        self.on_click = Some(Box::new(handler));
        self
    }
}

impl RenderOnce for Button {
    fn render(self, _: &mut Window, cx: &mut App) -> impl IntoElement {
        let theme = *cx.theme();
        let (bg, fg, border, hover) = match self.variant {
            Variant::Primary => (theme.accent, theme.accent_text, theme.accent, theme.accent.opacity(0.88)),
            Variant::Secondary => (theme.surface, theme.text, theme.border_strong, theme.hover),
            Variant::Ghost => (gpui::transparent_black(), theme.muted, gpui::transparent_black(), theme.hover),
        };
        let disabled = self.disabled;
        let mut el = div()
            .id(self.id)
            .flex()
            .flex_none()
            .items_center()
            .gap_1p5()
            .h(px(if self.small { 24. } else { 28. }))
            .px(px(if self.small { 8. } else { 10. }))
            .rounded(px(6.))
            .border_1()
            .border_color(border)
            .bg(bg)
            .text_color(fg)
            .text_size(px(if self.small { 12. } else { 13. }))
            .font_weight(FontWeight::MEDIUM)
            .whitespace_nowrap()
            .child(self.label)
            .when_some(self.shortcut, |el, keys| {
                el.child(
                    div()
                        .text_size(px(11.))
                        .font_weight(FontWeight::NORMAL)
                        .text_color(if self.variant == Variant::Primary { fg.opacity(0.75) } else { theme.faint })
                        .child(keys),
                )
            });
        if disabled {
            el = el.opacity(0.5);
        } else {
            el = el.cursor_pointer().hover(move |s| {
                if self.variant == Variant::Primary {
                    s.bg(hover)
                } else {
                    s.bg(hover).text_color(theme.text)
                }
            });
            if let Some(handler) = self.on_click {
                el = el.on_click(move |event, window, cx| {
                    cx.stop_propagation();
                    handler(event, window, cx)
                });
            }
        }
        el
    }
}

pub fn kbd(keys: &str, cx: &App) -> impl IntoElement {
    let theme = cx.theme();
    div()
        .flex_none()
        .px(px(5.))
        .h(px(18.))
        .flex()
        .items_center()
        .rounded(px(4.))
        .border_1()
        .border_color(theme.border_strong)
        .bg(theme.surface)
        .text_size(px(11.))
        .text_color(theme.muted)
        .child(shortcut_label(keys))
}

pub fn chip(label: impl Into<SharedString>, color: Hsla) -> impl IntoElement {
    div()
        .flex_none()
        .px(px(6.))
        .h(px(18.))
        .flex()
        .items_center()
        .rounded(px(9.))
        .bg(color.opacity(0.14))
        .text_color(color)
        .text_size(px(11.))
        .font_weight(FontWeight::MEDIUM)
        .child(label.into())
}

pub fn dot(color: Hsla) -> impl IntoElement {
    div().flex_none().size(px(7.)).rounded_full().bg(color)
}

pub fn ring(color: Hsla) -> impl IntoElement {
    div().flex_none().size(px(7.)).rounded_full().border_1().border_color(color)
}

pub fn section_label(label: impl Into<SharedString>, cx: &App) -> impl IntoElement {
    div()
        .text_size(px(11.))
        .font_weight(FontWeight::SEMIBOLD)
        .text_color(cx.theme().faint)
        .child(label.into())
}

pub fn mono(text: impl Into<SharedString>) -> gpui::Div {
    div().font_family(MONO_FONT).text_size(px(12.)).child(text.into())
}

pub fn empty_state(title: impl Into<SharedString>, detail: impl Into<SharedString>, action: Option<AnyElement>, cx: &App) -> impl IntoElement {
    let theme = cx.theme();
    div()
        .size_full()
        .flex()
        .flex_col()
        .items_center()
        .justify_center()
        .gap_2()
        .p_8()
        .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title.into()))
        .child(div().max_w(px(420.)).text_center().text_size(px(13.)).text_color(theme.muted).child(detail.into()))
        .when_some(action, |el, action| el.child(div().pt_2().child(action)))
}

pub fn shortcut_label(keys: &str) -> String {
    let mac = cfg!(target_os = "macos");
    keys.split(' ')
        .map(|stroke| {
            let parts: Vec<&str> = stroke.split('-').collect();
            let mut out = Vec::new();
            for (i, part) in parts.iter().enumerate() {
                let last = i + 1 == parts.len();
                let label = match (*part, last) {
                    ("secondary", false) | ("cmd", false) if mac => "⌘".to_string(),
                    ("secondary", false) => "Ctrl".to_string(),
                    ("ctrl", false) => if mac { "⌃".to_string() } else { "Ctrl".to_string() },
                    ("shift", false) => if mac { "⇧".to_string() } else { "Shift".to_string() },
                    ("alt", false) => if mac { "⌥".to_string() } else { "Alt".to_string() },
                    ("enter", true) => "↵".to_string(),
                    ("escape", true) => "Esc".to_string(),
                    ("up", true) => "↑".to_string(),
                    ("down", true) => "↓".to_string(),
                    ("left", true) => "←".to_string(),
                    ("right", true) => "→".to_string(),
                    ("backspace", true) => "⌫".to_string(),
                    ("space", true) => "Space".to_string(),
                    (key, _) => key.to_uppercase(),
                };
                out.push(label);
            }
            if mac { out.join("") } else { out.join("+") }
        })
        .collect::<Vec<_>>()
        .join(" ")
}

pub fn sandbox_state_color(state: &str, cx: &App) -> Hsla {
    let theme = cx.theme();
    match state {
        "running" => theme.success,
        "error" => theme.danger,
        "stopped" => theme.faint,
        _ => theme.warning,
    }
}

pub fn platform_keys(keys: &str) -> String {
    let secondary = if cfg!(target_os = "macos") { "cmd" } else { "ctrl" };
    keys.split(' ')
        .map(|stroke| stroke.split('-').map(|part| if part == "secondary" { secondary } else { part }).collect::<Vec<_>>().join("-"))
        .collect::<Vec<_>>()
        .join(" ")
}

pub fn bind<A: gpui::Action>(keys: &str, action: A, context: Option<&str>) -> gpui::KeyBinding {
    let keys: &'static str = Box::leak(platform_keys(keys).into_boxed_str());
    gpui::KeyBinding::new(keys, action, context)
}
