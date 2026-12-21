use gpui::{App, ClipboardItem, ElementId, FontWeight, Hsla, SharedString, div, prelude::*, px};

use crate::theme::{MONO_FONT, Theme};
use crate::ui::{self, Icon};

pub struct TipText(pub SharedString);

impl Render for TipText {
    fn render(&mut self, _: &mut gpui::Window, cx: &mut gpui::Context<Self>) -> impl IntoElement {
        let theme = *crate::theme::ActiveTheme::theme(&**cx);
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
            .font_family(crate::theme::UI_FONT)
            .child(self.0.clone())
    }
}

pub fn switch(id: impl Into<ElementId>, on: bool, disabled: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let track = if on { theme.accent } else { theme.border_strong };
    div()
        .id(id.into())
        .flex_none()
        .w(px(30.))
        .h(px(18.))
        .rounded_full()
        .bg(track)
        .p(px(2.))
        .flex()
        .when(on, |d| d.justify_end())
        .when(disabled, |d| d.opacity(0.5))
        .when(!disabled, |d| d.cursor_pointer())
        .child(div().size(px(14.)).rounded_full().bg(if on { theme.accent_text } else { theme.surface }).shadow_sm())
}

pub fn card_header(title: impl Into<SharedString>, aside: Option<gpui::AnyElement>, theme: &Theme) -> gpui::Div {
    div()
        .px_4()
        .py_3()
        .flex()
        .items_center()
        .gap_3()
        .border_b_1()
        .border_color(theme.border)
        .child(div().flex_1().min_w_0().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title.into()))
        .children(aside)
}

pub fn label(text: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
    div().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(text.into())
}

pub fn hint(text: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
    div().text_size(px(12.)).line_height(px(17.)).text_color(theme.faint).child(text.into())
}

pub fn badge(text: impl Into<SharedString>, color: Hsla, theme: &Theme) -> gpui::Div {
    div()
        .flex_none()
        .px(px(7.))
        .h(px(19.))
        .flex()
        .items_center()
        .gap_1()
        .rounded(px(5.))
        .bg(if color == theme.muted { theme.field } else { color.opacity(0.14) })
        .text_size(px(11.5))
        .font_weight(FontWeight::MEDIUM)
        .text_color(color)
        .child(text.into())
}

pub fn callout(icon: Icon, text: impl Into<SharedString>, color: Hsla, theme: &Theme) -> gpui::Div {
    div()
        .w_full()
        .px_3()
        .py_2p5()
        .rounded(px(8.))
        .border_1()
        .border_color(if color == theme.muted { theme.border } else { color.opacity(0.4) })
        .bg(if color == theme.muted { theme.field } else { color.opacity(0.08) })
        .flex()
        .items_start()
        .gap_2()
        .text_size(px(12.5))
        .line_height(px(18.))
        .text_color(if color == theme.muted { theme.text } else { color })
        .child(div().pt(px(2.)).child(ui::icon(icon, 14., color)))
        .child(div().flex_1().min_w_0().child(text.into()))
}

pub fn code_block(id: impl Into<ElementId>, code: impl Into<SharedString>, copied: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let code: SharedString = code.into();
    let copy = code.clone();
    div()
        .id(id.into())
        .w_full()
        .rounded(px(8.))
        .bg(theme.code_bg)
        .border_1()
        .border_color(theme.border)
        .pl_3()
        .pr_1()
        .py_1p5()
        .flex()
        .items_start()
        .gap_2()
        .child(div().flex_1().min_w_0().py(px(3.)).font_family(MONO_FONT).text_size(px(12.)).line_height(px(18.)).text_color(theme.text).child(code))
        .child(
            div()
                .id("copy")
                .flex_none()
                .size(px(24.))
                .rounded(px(6.))
                .flex()
                .items_center()
                .justify_center()
                .cursor_pointer()
                .hover(|s| s.bg(theme.hover))
                .child(ui::icon(if copied { Icon::Check } else { Icon::Copy }, 13., if copied { theme.success } else { theme.muted }))
                .on_click(move |_, _, cx| {
                    cx.write_to_clipboard(ClipboardItem::new_string(copy.to_string()));
                }),
        )
}

pub fn segmented<T: Copy + PartialEq + 'static>(
    id: &'static str,
    options: &[(T, &'static str)],
    selected: T,
    theme: &Theme,
    on_pick: impl Fn(T, &mut gpui::Window, &mut App) + Clone + 'static,
) -> gpui::Div {
    div().flex().flex_none().p(px(2.)).gap(px(2.)).rounded(px(7.)).bg(theme.field).children(options.iter().enumerate().map(|(i, (value, text))| {
        let value = *value;
        let on = value == selected;
        let pick = on_pick.clone();
        div()
            .id((id, i))
            .px_2()
            .h(px(22.))
            .flex()
            .items_center()
            .rounded(px(5.))
            .text_size(px(12.))
            .font_weight(FontWeight::MEDIUM)
            .text_color(if on { theme.text } else { theme.muted })
            .when(on, |d| d.bg(theme.surface).shadow_sm())
            .when(!on, |d| d.cursor_pointer().hover(|s| s.text_color(theme.text)))
            .on_click(move |_, window, cx| pick(value, window, cx))
            .child(*text)
    }))
}

pub fn planned_or(planned: u32, measured: f64) -> f64 {
    if planned > 0 { planned as f64 } else { measured }
}

pub fn format_memory(megabytes: f64) -> String {
    if megabytes == 0. || megabytes >= 1024. {
        let gigabytes = megabytes / 1024.;
        if gigabytes.fract() == 0. { format!("{gigabytes:.0} GB") } else { format!("{gigabytes:.1} GB") }
    } else {
        format!("{megabytes:.0} MB")
    }
}

pub fn format_disk(gigabytes: f64) -> String {
    if gigabytes >= 1000. {
        if gigabytes % 1000. == 0. { format!("{:.0} TB", gigabytes / 1000.) } else { format!("{:.1} TB", gigabytes / 1000.) }
    } else {
        format!("{:.0} GB", gigabytes.round())
    }
}

pub fn size_summary(cpus: u32, memory_mb: u32, disk_gb: u32) -> String {
    format!("{cpus} vCPU · {} · {disk_gb} GB", format_memory(memory_mb as f64))
}

pub fn format_copied(bytes: u64) -> String {
    let megabytes = bytes / 1_048_576;
    if megabytes < 1024 { format!("{megabytes} MB") } else { format!("{:.1} GB", megabytes as f64 / 1024.) }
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

pub fn since(iso: &str) -> Option<String> {
    let then = crate::time::parse_rfc3339(iso)?;
    Some(uptime((crate::time::now() - then) as f64))
}

const SENTENCE_STARTERS: [&str; 29] = ["the", "this", "that", "these", "those", "invalid", "no", "not", "could", "unknown", "a", "an", "you", "your", "only", "names", "there", "nobody", "nothing", "it", "its", "too", "pick", "give", "paste", "enter", "choose", "write", "unexpected"];

pub fn as_sentence(message: &str) -> String {
    let first_len = message.find(|c: char| !c.is_ascii_lowercase()).unwrap_or(message.len());
    let next = message[first_len..].chars().next();
    let starts = first_len > 0 && next.is_some_and(|c| c.is_whitespace() || ":,;'".contains(c)) && SENTENCE_STARTERS.contains(&&message[..first_len]);
    if !starts {
        return message.to_string();
    }
    message[..1].to_uppercase() + &message[1..]
}

pub fn typed_name(value: &str) -> String {
    value.to_lowercase().chars().map(|c| if c.is_whitespace() || c == '_' { '-' } else { c }).collect()
}

pub fn fork_name_for(source: &str) -> String {
    let stem: String = source.chars().take(40 - "-fork".len()).collect();
    format!("{}-fork", stem.trim_end_matches('-'))
}

pub fn uptime(seconds: f64) -> String {
    if seconds < 60. { "<1m".into() } else { format_duration(seconds) }
}

pub fn time_ago(iso: &str) -> String {
    let Some(then) = crate::time::parse_rfc3339(iso) else { return "never".into() };
    let seconds = (crate::time::now() - then) as f64;
    if seconds < 45. {
        return "just now".into();
    }
    format!("{} ago", format_duration(seconds).split(' ').next().unwrap_or_default())
}

pub fn time_until(iso: &str) -> String {
    let Some(then) = crate::time::parse_rfc3339(iso) else { return String::new() };
    let seconds = (then - crate::time::now()) as f64;
    if seconds <= 0. {
        "now".into()
    } else if seconds <= 60. {
        "in a minute".into()
    } else {
        format!("in {}", format_duration(seconds))
    }
}

pub fn zone(name: &str) -> jiff::tz::TimeZone {
    if name.is_empty() {
        return jiff::tz::TimeZone::system();
    }
    jiff::tz::TimeZone::get(name).unwrap_or_else(|_| jiff::tz::TimeZone::system())
}

pub fn zone_name(name: &str) -> String {
    if !name.is_empty() && name != "unset" {
        return name.to_string();
    }
    jiff::tz::TimeZone::system().iana_name().unwrap_or("UTC").to_string()
}

pub fn zone_label(name: &str) -> String {
    let short = jiff::Timestamp::now().to_zoned(zone(name)).strftime("%Z").to_string();
    let spoken = ["EST", "EDT", "CST", "CDT", "MST", "MDT", "PST", "PDT", "AKST", "AKDT", "HST"];
    if spoken.contains(&short.as_str()) && short != name { format!("{name} ({short})") } else { name.to_string() }
}

fn zoned(iso: &str, zone_name: &str) -> Option<jiff::Zoned> {
    let seconds = crate::time::parse_rfc3339(iso)?;
    Some(jiff::Timestamp::from_second(seconds).ok()?.to_zoned(zone(zone_name)))
}

pub fn format_when(iso: &str, zone_name: &str) -> String {
    let Some(when) = zoned(iso, zone_name) else { return "—".into() };
    let today = jiff::Timestamp::now().to_zoned(zone(zone_name));
    let offset = when.date().since(today.date()).map(|span| span.get_days()).unwrap_or(i32::MAX);
    let time = when.strftime("%H:%M").to_string();
    match offset {
        0 => format!("today {time}"),
        1 => format!("tomorrow {time}"),
        -1 => format!("yesterday {time}"),
        2..=6 => format!("{} {time}", when.strftime("%a")),
        _ if when.year() == today.year() => format!("{}, {time}", when.strftime("%b %-d")),
        _ => format!("{}, {time}", when.strftime("%b %-d, %Y")),
    }
}

pub fn format_date(iso: &str, zone_name: &str) -> String {
    match zoned(iso, zone_name) {
        Some(when) => when.strftime("%b %-d, %Y, %H:%M %Z").to_string(),
        None => "—".into(),
    }
}

pub fn plain(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for line in text.lines() {
        let mut line = line.trim_start();
        while let Some(rest) = line.strip_prefix('#') {
            line = rest;
        }
        line = line.trim_start();
        for marker in ["> ", "- [ ] ", "- [x] ", "- ", "* ", "+ "] {
            if let Some(rest) = line.strip_prefix(marker) {
                line = rest;
                break;
            }
        }
        if !out.is_empty() && !line.is_empty() {
            out.push(' ');
        }
        out.push_str(line);
    }
    let mut result = String::with_capacity(out.len());
    let chars: Vec<char> = out.chars().collect();
    let mut i = 0;
    while i < chars.len() {
        let c = chars[i];
        if c == '[' {
            if let Some(close) = chars[i..].iter().position(|&c| c == ']').map(|p| p + i) {
                if chars.get(close + 1) == Some(&'(') {
                    if let Some(end) = chars[close..].iter().position(|&c| c == ')').map(|p| p + close) {
                        result.extend(&chars[i + 1..close]);
                        i = end + 1;
                        continue;
                    }
                }
            }
        }
        if c == '*' || c == '`' || (c == '_' && chars.get(i + 1) == Some(&'_')) {
            i += if c == '_' { 2 } else { 1 };
            continue;
        }
        result.push(c);
        i += 1;
    }
    result.split_whitespace().collect::<Vec<_>>().join(" ")
}

pub fn request<T, F>(store: &gpui::Entity<crate::store::Store>, cx: &mut App, f: F) -> gpui::Task<crate::api::ApiResult<T>>
where
    F: FnOnce(&crate::api::Client) -> crate::api::ApiResult<T> + Send + 'static,
    T: Send + 'static,
{
    let client = store.read(cx).client.clone();
    cx.background_executor().spawn(async move {
        match client {
            Some(client) => f(&client),
            None => Err(crate::api::ApiError { status: 401, message: "You are signed out".into(), link: None, fits: None }),
        }
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn strips_markdown() {
        assert_eq!(plain("**Done.** Ran `make test` and [opened](https://x.y) the PR\n- item"), "Done. Ran make test and opened the PR item");
        assert_eq!(plain("## Heading\nsnake_case stays"), "Heading snake_case stays");
    }

    #[test]
    fn formats_like_the_web() {
        assert_eq!(format_memory(16384.), "16 GB");
        assert_eq!(format_memory(1536.), "1.5 GB");
        assert_eq!(format_memory(512.), "512 MB");
        assert_eq!(size_summary(8, 16384, 100), "8 vCPU · 16 GB · 100 GB");
        assert_eq!(format_memory(planned_or(16384, 15974.)), "16 GB");
        assert_eq!(format_disk(planned_or(0, 96.)), "96 GB");
        assert_eq!(format_duration(29. * 3600. + 120.), "1d 5h");
        assert_eq!(format_duration(3700.), "1h 1m");
        assert_eq!(typed_name("My App_two"), "my-app-two");
        assert_eq!(fork_name_for("alpha"), "alpha-fork");
        assert_eq!(fork_name_for("us-sandboxes-c-with-a-very-long-name-xyz"), "us-sandboxes-c-with-a-very-long-nam-fork");
        assert_eq!(fork_name_for("abcdefghij-abcdefghij-abcdefghij-a-bcdef"), "abcdefghij-abcdefghij-abcdefghij-a-fork");
        assert_eq!(as_sentence("no worker has room for 4 GB"), "No worker has room for 4 GB");
        assert_eq!(as_sentence("sandbox is busy"), "sandbox is busy");
        assert_eq!(as_sentence("no"), "no");
        assert_eq!(uptime(20.), "<1m");
        assert_eq!(uptime(61.), "1m");
    }
}
