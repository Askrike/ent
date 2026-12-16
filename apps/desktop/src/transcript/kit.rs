use gpui::{
    AnyElement, Context, Div, Entity, FontWeight, Hsla, IntoElement, ParentElement, Render, SharedString, Stateful, Styled, Svg,
    Window, div, prelude::*, px, svg,
};

use crate::input::TextInput;
use crate::theme::{ActiveTheme, MONO_FONT, Theme, UI_FONT};

macro_rules! extra_icons {
    ($($name:literal),* $(,)?) => {
        pub fn extra_icon(path: &str) -> Option<&'static [u8]> {
            match path {
                $(concat!("icons/", $name, ".svg") => Some(include_bytes!(concat!("../../assets/icons/", $name, ".svg"))),)*
                _ => None,
            }
        }
    };
}

extra_icons!(
    "archive", "archiveRestore", "link", "paperclip", "keyboard", "folder", "eye", "shield", "cornerDownLeft", "plug",
    "circleCheck", "alert", "download", "users", "maximize", "slack", "arrowDown",
);

pub fn glyph(name: &str, size: f32, color: Hsla) -> Svg {
    svg().path(SharedString::from(format!("icons/{name}.svg"))).flex_none().size(px(size)).text_color(color)
}

pub struct Hint(pub SharedString);

impl Render for Hint {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        hint_box(self.0.clone(), &theme)
    }
}

fn hint_box(text: SharedString, theme: &Theme) -> Div {
    div()
        .max_w(px(360.))
        .px_2()
        .py_1()
        .rounded(px(6.))
        .bg(theme.elevated)
        .border_1()
        .border_color(theme.border_strong)
        .shadow_md()
        .text_size(px(12.))
        .text_color(theme.text)
        .font_family(UI_FONT)
        .child(text)
}

pub fn tip(text: impl Into<SharedString>) -> impl Fn(&mut Window, &mut gpui::App) -> gpui::AnyView + 'static {
    let text: SharedString = text.into();
    move |_, cx| cx.new(|_| Hint(text.clone())).into()
}

pub fn tool_button(id: impl Into<gpui::ElementId>, icon: &str, label: impl Into<SharedString>, theme: &Theme) -> Stateful<Div> {
    tinted_tool_button(id, icon, label, theme.muted, theme)
}

pub fn tinted_tool_button(id: impl Into<gpui::ElementId>, icon: &str, label: impl Into<SharedString>, tint: Hsla, theme: &Theme) -> Stateful<Div> {
    let label: SharedString = label.into();
    let (hover, text) = (theme.hover, theme.text);
    div()
        .id(id.into())
        .flex_none()
        .flex()
        .items_center()
        .gap_1p5()
        .h(px(26.))
        .px(px(if label.is_empty() { 6. } else { 8. }))
        .rounded(px(6.))
        .text_size(px(12.5))
        .font_weight(FontWeight::MEDIUM)
        .text_color(tint)
        .whitespace_nowrap()
        .cursor_pointer()
        .hover(move |s| s.bg(hover).text_color(text))
        .child(glyph(icon, 14., tint))
        .when(!label.is_empty(), |d| d.child(label))
}

pub fn pill_button(id: impl Into<gpui::ElementId>, icon: Option<&str>, label: impl Into<SharedString>, primary: bool, theme: &Theme) -> Stateful<Div> {
    let (bg, fg, border) = if primary { (theme.accent, theme.accent_text, theme.accent) } else { (theme.control, theme.text, theme.border_strong) };
    let hover = theme.hover;
    div()
        .id(id.into())
        .flex_none()
        .flex()
        .items_center()
        .justify_center()
        .gap_1p5()
        .h(px(26.))
        .px(px(10.))
        .rounded(px(7.))
        .bg(bg)
        .border_1()
        .border_color(border)
        .text_color(fg)
        .text_size(px(12.5))
        .font_weight(FontWeight::MEDIUM)
        .whitespace_nowrap()
        .cursor_pointer()
        .hover(move |s| if primary { s.opacity(0.85) } else { s.bg(hover) })
        .when_some(icon.map(String::from), |d, icon| d.child(glyph(&icon, 13., fg)))
        .child(label.into())
}

pub fn card(theme: &Theme) -> Div {
    div()
        .w_full()
        .rounded(px(12.))
        .border_1()
        .border_color(theme.border_strong)
        .bg(theme.surface)
        .p(px(14.))
        .flex()
        .flex_col()
        .gap_2p5()
}

pub fn card_head(icon: &str, title: impl Into<SharedString>, site: impl Into<SharedString>, tone: Hsla, theme: &Theme) -> Div {
    let site: SharedString = site.into();
    div()
        .flex()
        .items_center()
        .gap_2p5()
        .child(
            div()
                .flex_none()
                .size(px(30.))
                .rounded(px(8.))
                .bg(tone.opacity(0.12))
                .flex()
                .items_center()
                .justify_center()
                .child(glyph(icon, 15., tone)),
        )
        .child(
            div()
                .flex_1()
                .min_w_0()
                .flex()
                .flex_col()
                .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title.into()))
                .when(!site.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).truncate().child(site))),
        )
}

pub fn reason(text: impl Into<SharedString>, theme: &Theme) -> Div {
    div().text_size(px(13.)).text_color(theme.muted).child(text.into())
}

pub fn done_row(icon: &str, color: Hsla, muted: bool, content: impl IntoElement, theme: &Theme) -> Div {
    div()
        .w_full()
        .flex()
        .items_start()
        .gap_2()
        .px_3()
        .py_2()
        .rounded(px(10.))
        .border_1()
        .border_color(theme.border)
        .when(!muted, |d| d.bg(theme.surface))
        .text_size(px(13.))
        .text_color(if muted { theme.muted } else { theme.text })
        .child(div().pt(px(2.)).child(glyph(icon, 14., color)))
        .child(div().flex_1().min_w_0().flex().flex_col().gap_0p5().child(content))
}

pub fn strong(text: impl Into<SharedString>, theme: &Theme) -> Div {
    div().font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(text.into())
}

pub fn detail(text: impl Into<SharedString>, theme: &Theme) -> Div {
    div().text_size(px(12.)).text_color(theme.muted).child(text.into())
}

pub fn line(parts: Vec<AnyElement>) -> Div {
    div().flex().flex_wrap().items_baseline().gap_x(px(4.)).children(parts)
}

pub fn field(input: &Entity<TextInput>, mono: bool, invalid: bool, theme: &Theme) -> Div {
    div()
        .rounded(px(8.))
        .border_1()
        .border_color(if invalid { theme.danger } else { theme.border_strong })
        .bg(theme.app)
        .px_3()
        .py_1p5()
        .text_size(px(13.))
        .line_height(px(20.))
        .text_color(theme.text)
        .when(mono, |d| d.font_family(MONO_FONT))
        .child(input.clone())
}

pub fn label(text: impl Into<SharedString>, theme: &Theme) -> Div {
    div().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(text.into())
}

pub fn key_cap(text: impl Into<SharedString>, theme: &Theme) -> Div {
    div()
        .flex_none()
        .min_w(px(18.))
        .h(px(18.))
        .px(px(5.))
        .flex()
        .items_center()
        .justify_center()
        .rounded(px(4.))
        .border_1()
        .border_color(theme.border_strong)
        .bg(theme.field)
        .text_size(px(11.))
        .text_color(theme.muted)
        .child(text.into())
}

pub fn quick_key(id: impl Into<gpui::ElementId>, text: impl Into<SharedString>, disabled: bool, theme: &Theme) -> Stateful<Div> {
    let hover = theme.hover;
    div()
        .id(id.into())
        .flex_none()
        .min_w(px(30.))
        .h(px(26.))
        .px_2()
        .flex()
        .items_center()
        .justify_center()
        .rounded(px(6.))
        .border_1()
        .border_color(theme.border_strong)
        .bg(theme.control)
        .text_size(px(12.))
        .font_family(MONO_FONT)
        .text_color(theme.text)
        .when(disabled, |d| d.opacity(0.45))
        .when(!disabled, |d| d.cursor_pointer().hover(move |s| s.bg(hover)))
        .child(text.into())
}

pub fn error_text(text: impl Into<SharedString>, theme: &Theme) -> Div {
    div().text_size(px(12.)).text_color(theme.danger).child(text.into())
}
