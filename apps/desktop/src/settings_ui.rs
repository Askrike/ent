use std::sync::Arc;

use gpui::{AnyElement, App, ClickEvent, ElementId, Entity, FontWeight, Hsla, ImageFormat, SharedString, Window, div, img, prelude::*, px, svg};

use crate::input::TextInput;
use crate::theme::{ActiveTheme, MONO_FONT, Theme};

macro_rules! settings_icons {
    ($($name:literal),* $(,)?) => {
        pub fn icon_bytes(path: &str) -> Option<&'static [u8]> {
            match path {
                $(concat!("icons/settings/", $name, ".svg") => Some(include_bytes!(concat!("../assets/icons/settings/", $name, ".svg"))),)*
                _ => None,
            }
        }
    };
}

settings_icons!("user", "github", "asterisk", "bell", "branch", "braces", "plug", "sparkles", "alert", "info", "link", "slack", "circleCheck");

macro_rules! app_logos {
    ($($id:literal => $file:literal),* $(,)?) => {
        fn logo_bytes(id: &str) -> Option<(&'static [u8], ImageFormat)> {
            match id {
                $($id => Some((include_bytes!(concat!("../assets/app-logos/", $file)), if $file.ends_with(".png") { ImageFormat::Png } else { ImageFormat::Svg })),)*
                _ => None,
            }
        }
    };
}

app_logos!(
    "asana" => "asana.svg",
    "atlassian" => "atlassian.svg",
    "box" => "box.svg",
    "canva" => "canva.svg",
    "clickup" => "clickup.svg",
    "close" => "close.png",
    "cloudflare" => "cloudflare.svg",
    "ent-garden" => "ent.svg",
    "figma" => "figma.svg",
    "gmail" => "gmail.svg",
    "granola" => "granola.svg",
    "hubspot" => "hubspot.svg",
    "intercom" => "intercom.svg",
    "linear" => "linear.svg",
    "neon" => "neon.svg",
    "notion" => "notion.svg",
    "outlook" => "outlook.svg",
    "paypal" => "paypal.svg",
    "paypal-sandbox" => "paypal.svg",
    "posthog" => "posthog.svg",
    "sentry" => "sentry.svg",
    "slack" => "slack.svg",
    "stripe" => "stripe.svg",
    "supabase" => "supabase.svg",
    "vercel" => "vercel.svg",
    "webflow" => "webflow.svg",
    "zapier" => "zapier.svg",
    "google.com" => "google.svg",
    "github.com" => "github.svg",
    "microsoft.com" => "microsoft.svg",
    "apple.com" => "apple.svg",
);

#[derive(Clone, Copy, PartialEq)]
pub enum Glyph {
    User,
    GitHub,
    Asterisk,
    Bell,
    Branch,
    Braces,
    Plug,
    Sparkles,
    Alert,
    Info,
    Link,
    Slack,
    CircleCheck,
    Clock,
    Stop,
    Sandbox,
    Search,
    Key,
    Settings,
    Lock,
    Plus,
    Pencil,
    Trash,
    X,
    Restart,
    External,
    Check,
    Copy,
    Monitor,
    FileText,
    ChevronDown,
    ChevronUp,
}

impl Glyph {
    pub fn path(self) -> &'static str {
        match self {
            Glyph::User => "icons/settings/user.svg",
            Glyph::GitHub => "icons/settings/github.svg",
            Glyph::Asterisk => "icons/settings/asterisk.svg",
            Glyph::Bell => "icons/settings/bell.svg",
            Glyph::Branch => "icons/settings/branch.svg",
            Glyph::Braces => "icons/settings/braces.svg",
            Glyph::Plug => "icons/settings/plug.svg",
            Glyph::Sparkles => "icons/settings/sparkles.svg",
            Glyph::Alert => "icons/settings/alert.svg",
            Glyph::Info => "icons/settings/info.svg",
            Glyph::Link => "icons/settings/link.svg",
            Glyph::Slack => "icons/settings/slack.svg",
            Glyph::CircleCheck => "icons/settings/circleCheck.svg",
            Glyph::Clock => "icons/clock.svg",
            Glyph::Stop => "icons/stop.svg",
            Glyph::Sandbox => "icons/sandbox.svg",
            Glyph::Search => "icons/search.svg",
            Glyph::Key => "icons/key.svg",
            Glyph::Settings => "icons/settings.svg",
            Glyph::Lock => "icons/lock.svg",
            Glyph::Plus => "icons/plus.svg",
            Glyph::Pencil => "icons/pencil.svg",
            Glyph::Trash => "icons/trash.svg",
            Glyph::X => "icons/x.svg",
            Glyph::Restart => "icons/restart.svg",
            Glyph::External => "icons/external.svg",
            Glyph::Check => "icons/check.svg",
            Glyph::Copy => "icons/copy.svg",
            Glyph::Monitor => "icons/monitor.svg",
            Glyph::FileText => "icons/fileText.svg",
            Glyph::ChevronDown => "icons/chevronDown.svg",
            Glyph::ChevronUp => "icons/chevronUp.svg",
        }
    }
}

pub fn glyph(which: Glyph, size: f32, color: Hsla) -> gpui::Svg {
    svg().path(which.path()).flex_none().size(px(size)).text_color(color)
}

#[derive(Clone, Copy, PartialEq)]
pub enum Tone {
    Plain,
    Success,
    Warn,
}

pub fn tone_color(tone: Tone, theme: &Theme) -> Hsla {
    match tone {
        Tone::Plain => theme.muted,
        Tone::Success => theme.success,
        Tone::Warn => theme.warning,
    }
}

pub fn badge(label: impl Into<SharedString>, tone: Tone, theme: &Theme) -> gpui::Div {
    let color = tone_color(tone, theme);
    div()
        .flex_none()
        .h(px(19.))
        .px(px(7.))
        .flex()
        .items_center()
        .rounded_full()
        .bg(if tone == Tone::Plain { theme.field } else { color.opacity(0.14) })
        .text_size(px(11.))
        .font_weight(FontWeight::MEDIUM)
        .text_color(color)
        .whitespace_nowrap()
        .child(label.into())
}

pub fn card(id: impl Into<ElementId>, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    div()
        .id(id.into())
        .flex_none()
        .w_full()
        .rounded(px(12.))
        .bg(theme.surface)
        .border_1()
        .border_color(theme.border)
        .flex()
        .flex_col()
}

pub fn card_body() -> gpui::Div {
    div().p_4().flex().flex_col().gap_3()
}

pub fn logo_box(which: Glyph, theme: &Theme) -> gpui::Div {
    div().flex_none().size(px(38.)).rounded(px(9.)).bg(theme.field).border_1().border_color(theme.border).flex().items_center().justify_center().child(glyph(which, 19., theme.text))
}

pub fn head(logo: Option<AnyElement>, title: impl Into<SharedString>, badges: Vec<AnyElement>, description: Option<SharedString>, trailing: Vec<AnyElement>, theme: &Theme) -> gpui::Div {
    div()
        .flex()
        .items_start()
        .gap_3()
        .children(logo)
        .child(
            div()
                .flex_1()
                .min_w_0()
                .flex()
                .flex_col()
                .gap_1()
                .child(
                    div()
                        .flex()
                        .flex_wrap()
                        .items_center()
                        .gap_2()
                        .child(div().text_size(px(15.)).line_height(px(20.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title.into()))
                        .children(badges),
                )
                .when_some(description, |d, text| d.child(div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.muted).child(text))),
        )
        .child(div().flex_none().flex().items_center().gap_2().children(trailing))
}

pub fn hint(text: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
    div().text_size(px(12.)).line_height(px(17.)).text_color(theme.faint).child(text.into())
}

pub fn code_hint(parts: &[(&str, bool)], theme: &Theme) -> gpui::Div {
    let mut text = String::new();
    let mut highlights = Vec::new();
    for (part, code) in parts {
        let start = text.len();
        text.push_str(part);
        if *code {
            highlights.push((start..text.len(), gpui::HighlightStyle { color: Some(theme.text), background_color: Some(theme.code_bg), ..Default::default() }));
        }
    }
    div().text_size(px(12.)).line_height(px(18.)).text_color(theme.faint).child(gpui::StyledText::new(text).with_highlights(highlights))
}

pub fn error_text(message: Option<&String>, theme: &Theme) -> Option<AnyElement> {
    message.filter(|m| !m.is_empty()).map(|m| div().text_size(px(12.5)).line_height(px(18.)).text_color(theme.danger).child(m.clone()).into_any_element())
}

pub fn callout(which: Glyph, tone: Tone, body: impl IntoElement, theme: &Theme) -> gpui::Div {
    let color = if tone == Tone::Plain { theme.muted } else { tone_color(tone, theme) };
    div()
        .flex()
        .items_start()
        .gap_2p5()
        .px_3()
        .py_2p5()
        .rounded(px(9.))
        .bg(if tone == Tone::Plain { theme.field } else { color.opacity(0.09) })
        .border_1()
        .border_color(if tone == Tone::Plain { theme.border } else { color.opacity(0.28) })
        .text_size(px(12.5))
        .line_height(px(18.))
        .text_color(theme.text)
        .child(div().pt(px(1.)).child(glyph(which, 15., color)))
        .child(div().flex_1().min_w_0().flex().flex_col().gap_2().child(body))
}

pub fn switch(id: impl Into<ElementId>, on: bool, disabled: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let track = if on { theme.success } else { theme.border_strong };
    div()
        .id(id.into())
        .flex_none()
        .w(px(34.))
        .h(px(20.))
        .rounded_full()
        .bg(track)
        .p(px(2.))
        .flex()
        .when(on, |d| d.justify_end())
        .when(disabled, |d| d.opacity(0.5))
        .when(!disabled, |d| d.cursor_pointer())
        .child(div().size(px(16.)).rounded_full().bg(gpui::white()).shadow_sm())
}

pub fn field(input: &Entity<TextInput>, focused: bool, mono: bool, theme: &Theme) -> gpui::Div {
    div()
        .min_w_0()
        .h(px(32.))
        .px_2p5()
        .flex()
        .items_center()
        .rounded(px(8.))
        .border_1()
        .border_color(if focused { theme.focus_ring } else { theme.border_strong })
        .bg(theme.app)
        .text_size(px(13.))
        .line_height(px(18.))
        .text_color(theme.text)
        .when(mono, |d| d.font_family(MONO_FONT))
        .child(div().flex_1().min_w_0().overflow_hidden().child(input.clone()))
}

pub fn label(text: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
    div().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(text.into())
}

pub fn meter(label: impl Into<SharedString>, value: f64, display: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
    let fraction = (value / 100.).clamp(0., 1.) as f32;
    let color = if value >= 90. { theme.danger } else if value >= 75. { theme.warning } else { theme.text };
    div()
        .flex_1().min_w_0()
        .min_w(px(200.))
        .flex()
        .flex_col()
        .gap_1p5()
        .child(
            div()
                .flex()
                .items_center()
                .gap_2()
                .text_size(px(12.))
                .child(div().flex_1().min_w_0().truncate().text_color(theme.muted).child(label.into()))
                .child(div().flex_none().text_color(theme.text).child(display.into())),
        )
        .child(div().h(px(5.)).rounded_full().bg(theme.field).child(div().h_full().w(gpui::relative(fraction)).rounded_full().bg(color.opacity(0.85))))
}

pub fn select_trigger(id: impl Into<ElementId>, text: impl Into<SharedString>, open: bool, disabled: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let hover = theme.hover;
    div()
        .id(id.into())
        .flex_none()
        .h(px(30.))
        .pl_2p5()
        .pr_2()
        .flex()
        .items_center()
        .gap_2()
        .rounded(px(8.))
        .border_1()
        .border_color(if open { theme.focus_ring } else { theme.border_strong })
        .bg(theme.control)
        .text_size(px(12.5))
        .text_color(theme.text)
        .whitespace_nowrap()
        .when(disabled, |d| d.opacity(0.5))
        .when(!disabled, |d| d.cursor_pointer().hover(move |s| s.bg(hover)))
        .child(text.into())
        .child(glyph(Glyph::ChevronDown, 12., theme.faint))
}

pub fn app_mark(id: &str, name: &str, size: f32, theme: &Theme) -> AnyElement {
    if let Some((bytes, format)) = logo_bytes(id) {
        let image = Arc::new(gpui::Image::from_bytes(format, bytes.to_vec()));
        return div()
            .flex_none()
            .size(px(size))
            .rounded(px(size * 0.24))
            .bg(gpui::white())
            .border_1()
            .border_color(theme.border)
            .flex()
            .items_center()
            .justify_center()
            .child(img(image).size(px(size * 0.58)))
            .into_any_element();
    }
    let hue = app_hue(id) as f32 / 360.;
    let initial = name.chars().find(|c| c.is_alphanumeric()).map(|c| c.to_uppercase().to_string()).unwrap_or_else(|| "?".into());
    div()
        .flex_none()
        .size(px(size))
        .rounded(px(size * 0.24))
        .bg(gpui::hsla(hue, 0.55, if theme.dark { 0.32 } else { 0.9 }, 1.))
        .text_color(gpui::hsla(hue, 0.6, if theme.dark { 0.85 } else { 0.32 }, 1.))
        .flex()
        .items_center()
        .justify_center()
        .text_size(px(size * 0.45))
        .font_weight(FontWeight::SEMIBOLD)
        .child(initial)
        .into_any_element()
}

pub fn provider_logo(host: &str, size: f32) -> Option<AnyElement> {
    logo_bytes(host).map(|(bytes, format)| img(Arc::new(gpui::Image::from_bytes(format, bytes.to_vec()))).flex_none().size(px(size)).into_any_element())
}

pub fn app_hue(id: &str) -> u32 {
    let mut hash: u32 = 0;
    for unit in id.encode_utf16() {
        hash = hash.wrapping_mul(31).wrapping_add(unit as u32);
    }
    hash % 360
}

type Handler = Box<dyn Fn(&ClickEvent, &mut Window, &mut App) + 'static>;

#[derive(Clone, Copy, PartialEq)]
pub enum Look {
    Primary,
    Secondary,
    Ghost,
}

#[derive(IntoElement)]
pub struct Btn {
    id: ElementId,
    label: SharedString,
    glyph: Option<Glyph>,
    look: Look,
    danger: bool,
    quiet: bool,
    small: bool,
    disabled: bool,
    busy: bool,
    tooltip: Option<SharedString>,
    on_click: Option<Handler>,
}

pub fn btn(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Btn {
    Btn { id: id.into(), label: label.into(), glyph: None, look: Look::Secondary, danger: false, quiet: false, small: false, disabled: false, busy: false, tooltip: None, on_click: None }
}

impl Btn {
    pub fn primary(mut self) -> Self {
        self.look = Look::Primary;
        self
    }
    pub fn ghost(mut self) -> Self {
        self.look = Look::Ghost;
        self
    }
    pub fn danger(mut self) -> Self {
        self.danger = true;
        self
    }
    pub fn quiet_danger(mut self) -> Self {
        self.look = Look::Ghost;
        self.danger = true;
        self.quiet = true;
        self
    }
    pub fn small(mut self) -> Self {
        self.small = true;
        self
    }
    pub fn glyph(mut self, which: Glyph) -> Self {
        self.glyph = Some(which);
        self
    }
    pub fn disabled(mut self, disabled: bool) -> Self {
        self.disabled = disabled;
        self
    }
    pub fn busy(mut self, busy: bool) -> Self {
        self.busy = busy;
        self.disabled = self.disabled || busy;
        self
    }
    pub fn tooltip(mut self, text: impl Into<SharedString>) -> Self {
        self.tooltip = Some(text.into());
        self
    }
    pub fn on_click(mut self, handler: impl Fn(&ClickEvent, &mut Window, &mut App) + 'static) -> Self {
        self.on_click = Some(Box::new(handler));
        self
    }
}

impl RenderOnce for Btn {
    fn render(self, _: &mut Window, cx: &mut App) -> impl IntoElement {
        let theme = *cx.theme();
        let (bg, fg, border) = match (self.look, self.danger) {
            (Look::Primary, false) => (theme.accent, theme.accent_text, theme.accent),
            (Look::Primary, true) => (theme.danger, gpui::white(), theme.danger),
            (Look::Secondary, false) => (theme.control, theme.text, theme.border_strong),
            (Look::Secondary, true) => (theme.control, theme.danger, theme.border_strong),
            (Look::Ghost, false) => (gpui::transparent_black(), theme.muted, gpui::transparent_black()),
            (Look::Ghost, true) if self.quiet => (gpui::transparent_black(), theme.muted, gpui::transparent_black()),
            (Look::Ghost, true) => (gpui::transparent_black(), theme.danger, gpui::transparent_black()),
        };
        let quiet = self.quiet;
        let hover_fg = match self.look {
            Look::Ghost if quiet => Some(theme.danger),
            Look::Ghost if !self.danger => Some(theme.text),
            _ => None,
        };
        let look = self.look;
        let danger = self.danger;
        let size = if self.small { 13. } else { 14. };
        let shown = if self.busy { Some(Glyph::Restart) } else { self.glyph };
        let mut el = div()
            .id(self.id)
            .flex()
            .flex_none()
            .items_center()
            .justify_center()
            .gap_1p5()
            .h(px(if self.small { 26. } else { 30. }))
            .px(px(if self.label.is_empty() { 6. } else if self.small { 9. } else { 12. }))
            .rounded(px(if self.small { 6. } else { 8. }))
            .bg(bg)
            .text_color(fg)
            .text_size(px(if self.small { 12. } else { 13. }))
            .font_weight(FontWeight::MEDIUM)
            .whitespace_nowrap()
            .when(look == Look::Secondary, |d| d.border_1().border_color(border))
            .group("settings-btn")
            .when_some(shown, |d, which| d.child(glyph(which, size, fg).when_some(hover_fg.filter(|_| !self.disabled), |g, color| g.group_hover("settings-btn", move |s| s.text_color(color)))))
            .when(!self.label.is_empty(), |d| d.child(self.label));
        if let Some(text) = self.tooltip {
            el = el.tooltip(move |_, cx| cx.new(|_| Tip(text.clone())).into());
        }
        if self.disabled {
            return el.opacity(0.5);
        }
        el = el.cursor_pointer().hover(move |s| match look {
            Look::Primary => s.opacity(0.85),
            Look::Secondary => s.bg(theme.hover),
            Look::Ghost if quiet => s.bg(theme.danger.opacity(0.08)).text_color(theme.danger),
            Look::Ghost if danger => s.bg(theme.hover),
            Look::Ghost => s.bg(theme.hover).text_color(theme.text),
        });
        if let Some(handler) = self.on_click {
            el = el.on_click(move |event, window, cx| {
                cx.stop_propagation();
                handler(event, window, cx)
            });
        }
        el
    }
}

pub struct Tip(pub SharedString);

impl Render for Tip {
    fn render(&mut self, _: &mut Window, cx: &mut gpui::Context<Self>) -> impl IntoElement {
        let theme = cx.theme();
        div()
            .px_2()
            .py_1()
            .rounded(px(6.))
            .bg(theme.elevated)
            .border_1()
            .border_color(theme.border_strong)
            .shadow_md()
            .text_size(px(12.))
            .text_color(theme.text)
            .child(self.0.clone())
    }
}

pub fn link_text(id: impl Into<ElementId>, text: impl Into<SharedString>, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let color = theme.link;
    div().id(id.into()).cursor_pointer().text_color(color).hover(move |s| s.underline()).child(text.into())
}

pub fn mono_chip(id: impl Into<ElementId>, which: Glyph, text: impl Into<SharedString>, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let hover = theme.hover;
    div()
        .id(id.into())
        .flex_none()
        .max_w(px(260.))
        .h(px(24.))
        .px_2()
        .flex()
        .items_center()
        .gap_1p5()
        .rounded(px(6.))
        .bg(theme.field)
        .border_1()
        .border_color(theme.border)
        .text_size(px(12.))
        .text_color(theme.text)
        .cursor_pointer()
        .hover(move |s| s.bg(hover))
        .child(glyph(which, 11., theme.muted))
        .child(div().min_w_0().truncate().child(text.into()))
}

pub fn format_duration(seconds: f64) -> String {
    if seconds < 60. {
        return format!("{}s", seconds.max(0.).floor() as i64);
    }
    let minutes = (seconds / 60.).floor() as i64;
    if minutes < 60 {
        return format!("{minutes}m");
    }
    let hours = minutes / 60;
    if hours < 24 {
        return format!("{hours}h {}m", minutes % 60);
    }
    format!("{}d {}h", hours / 24, hours % 24)
}

pub fn time_until(iso: &str, now: i64) -> Option<String> {
    let then = crate::time::parse_rfc3339(iso)?;
    let seconds = (then - now) as f64;
    if seconds <= 0. {
        return Some("now".into());
    }
    if seconds <= 60. {
        return Some("in a minute".into());
    }
    Some(format!("in {}", format_duration((seconds / 60.).ceil() * 60.)))
}

pub fn time_ago(iso: Option<&str>, now: i64) -> String {
    let Some(then) = iso.filter(|s| !s.is_empty()).and_then(crate::time::parse_rfc3339) else {
        return "never".into();
    };
    let seconds = (now - then) as f64;
    if seconds < 45. {
        return "just now".into();
    }
    let text = format_duration(seconds);
    format!("{} ago", text.split(' ').next().unwrap_or_default())
}

pub fn format_date(iso: Option<&str>, zone: &str) -> String {
    let Some(stamp) = iso.filter(|s| !s.is_empty()).and_then(|s| s.parse::<jiff::Timestamp>().ok()) else {
        return "—".into();
    };
    let tz = jiff::tz::TimeZone::get(if zone.is_empty() { "UTC" } else { zone }).unwrap_or(jiff::tz::TimeZone::UTC);
    stamp.to_zoned(tz).strftime("%b %-d, %Y, %H:%M %Z").to_string()
}

pub fn short_date(iso: &str) -> String {
    iso.parse::<jiff::Timestamp>().ok().map(|s| s.to_zoned(jiff::tz::TimeZone::system()).strftime("%b %-d, %Y").to_string()).unwrap_or_default()
}

pub fn device_zone() -> Option<String> {
    jiff::tz::TimeZone::system().iana_name().map(str::to_string).filter(|z| !z.is_empty())
}

pub fn zones() -> Vec<String> {
    let mut all: Vec<String> = jiff::tz::db().available().map(|name| name.to_string()).filter(|name| name.contains('/') && !name.starts_with("Etc/") && !name.starts_with("posix") && !name.starts_with("right") && name.chars().next().is_some_and(|c| c.is_ascii_uppercase())).collect();
    all.push("UTC".into());
    all.sort();
    all.dedup();
    all
}

pub fn zone_clock(zone: &str) -> String {
    let tz = jiff::tz::TimeZone::get(zone).unwrap_or(jiff::tz::TimeZone::UTC);
    jiff::Timestamp::now().to_zoned(tz).strftime("%H:%M %Z").to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn durations_read_like_the_dashboard() {
        assert_eq!(format_duration(30.), "30s");
        assert_eq!(format_duration(600.), "10m");
        assert_eq!(format_duration(3. * 3600. + 120.), "3h 2m");
        assert_eq!(format_duration(6. * 86400. + 20. * 3600. + 59.), "6d 20h");
    }

    #[test]
    fn times_until_and_ago() {
        let now = crate::time::parse_rfc3339("2026-12-16T10:00:00Z").unwrap();
        assert_eq!(time_until("2026-12-23T06:00:00Z", now).as_deref(), Some("in 6d 20h"));
        assert_eq!(time_until("2026-12-16T10:00:30Z", now).as_deref(), Some("in a minute"));
        assert_eq!(time_until("2026-12-16T09:00:00Z", now).as_deref(), Some("now"));
        assert_eq!(time_until("2026-12-16T10:09:30Z", now).as_deref(), Some("in 10m"));
        assert_eq!(time_until("2026-12-16T10:10:00Z", now).as_deref(), Some("in 10m"));
        assert_eq!(time_until("2026-12-16T10:01:30Z", now).as_deref(), Some("in 2m"));
        assert_eq!(time_ago(Some("2026-12-16T09:59:40Z"), now), "just now");
        assert_eq!(time_ago(Some("2026-12-14T09:00:00Z"), now), "2d ago");
        assert_eq!(time_ago(None, now), "never");
    }

    #[test]
    fn hues_match_the_dashboard() {
        assert_eq!(app_hue("a"), 97);
    }
}
