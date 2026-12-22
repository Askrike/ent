use std::borrow::Cow;

use gpui::{
    AnyElement, App, AssetSource, ClickEvent, ElementId, FontWeight, Hsla, IntoElement, ParentElement,
    RenderOnce, SharedString, Styled, Window, div, prelude::*, px, svg,
};

use crate::theme::{ActiveTheme, MONO_FONT, Theme};

pub struct Assets;

macro_rules! icons {
    ($($name:literal),* $(,)?) => {
        fn icon_bytes(path: &str) -> Option<&'static [u8]> {
            match path {
                $(concat!("icons/", $name, ".svg") => Some(include_bytes!(concat!("../assets/icons/", $name, ".svg"))),)*
                _ => None,
            }
        }
    };
}

icons!(
    "sandbox", "message", "repeat", "terminal", "monitor", "play", "stop", "plus", "copy", "check", "x",
    "external", "globe", "key", "chevronRight", "chevronDown", "search", "pencil", "arrowUp", "fileText",
    "filePen", "listChecks", "help", "bot", "wrench", "clock", "template", "settings", "fork", "restart", "trash",
    "lock", "users", "alert", "download", "arrowDown", "file", "slack", "cornerDownLeft", "plug", "chevronLeft",
    "loader", "folder", "archive", "archiveRestore", "book", "sort", "paperclip", "sparkles", "spinner", "circle",
    "logout", "logo", "phone", "eye", "github", "cpu", "memory", "disk", "maximize", "minimize", "pause", "user",
    "link", "more", "chevronUp",
);

impl AssetSource for Assets {
    fn load(&self, path: &str) -> gpui::Result<Option<Cow<'static, [u8]>>> {
        Ok(icon_bytes(path).or_else(|| crate::settings_ui::icon_bytes(path)).or_else(|| crate::transcript::extra_icon(path)).map(Cow::Borrowed))
    }

    fn list(&self, _path: &str) -> gpui::Result<Vec<SharedString>> {
        Ok(Vec::new())
    }
}

#[derive(Clone, Copy, PartialEq)]
pub enum Icon {
    Sandbox,
    Message,
    Repeat,
    Terminal,
    Monitor,
    Play,
    Stop,
    Plus,
    Copy,
    Check,
    X,
    External,
    Globe,
    Key,
    ChevronRight,
    ChevronDown,
    Search,
    Pencil,
    ArrowUp,
    FileText,
    FilePen,
    ListChecks,
    Help,
    Bot,
    Wrench,
    Clock,
    Template,
    Settings,
    Fork,
    Restart,
    Trash,
    Lock,
    Users,
    Alert,
    Download,
    ArrowDown,
    File,
    Slack,
    CornerDownLeft,
    Plug,
    ChevronLeft,
    Loader,
    Folder,
    Archive,
    ArchiveRestore,
    Book,
    Sort,
    Paperclip,
    Sparkles,
    Spinner,
    Circle,
    Logout,
    Logo,
    Phone,
    Eye,
    Github,
    Cpu,
    Memory,
    Disk,
    Maximize,
    Minimize,
    Pause,
    User,
    Link,
    More,
}

impl Icon {
    fn path(self) -> &'static str {
        match self {
            Icon::Sandbox => "icons/sandbox.svg",
            Icon::Message => "icons/message.svg",
            Icon::Repeat => "icons/repeat.svg",
            Icon::Terminal => "icons/terminal.svg",
            Icon::Monitor => "icons/monitor.svg",
            Icon::Play => "icons/play.svg",
            Icon::Stop => "icons/stop.svg",
            Icon::Plus => "icons/plus.svg",
            Icon::Copy => "icons/copy.svg",
            Icon::Check => "icons/check.svg",
            Icon::X => "icons/x.svg",
            Icon::External => "icons/external.svg",
            Icon::Globe => "icons/globe.svg",
            Icon::Key => "icons/key.svg",
            Icon::ChevronRight => "icons/chevronRight.svg",
            Icon::ChevronDown => "icons/chevronDown.svg",
            Icon::Search => "icons/search.svg",
            Icon::Pencil => "icons/pencil.svg",
            Icon::ArrowUp => "icons/arrowUp.svg",
            Icon::FileText => "icons/fileText.svg",
            Icon::FilePen => "icons/filePen.svg",
            Icon::ListChecks => "icons/listChecks.svg",
            Icon::Help => "icons/help.svg",
            Icon::Bot => "icons/bot.svg",
            Icon::Wrench => "icons/wrench.svg",
            Icon::Clock => "icons/clock.svg",
            Icon::Template => "icons/template.svg",
            Icon::Settings => "icons/settings.svg",
            Icon::Fork => "icons/fork.svg",
            Icon::Restart => "icons/restart.svg",
            Icon::Trash => "icons/trash.svg",
            Icon::Lock => "icons/lock.svg",
            Icon::Users => "icons/users.svg",
            Icon::Alert => "icons/alert.svg",
            Icon::Download => "icons/download.svg",
            Icon::ArrowDown => "icons/arrowDown.svg",
            Icon::File => "icons/file.svg",
            Icon::Slack => "icons/slack.svg",
            Icon::CornerDownLeft => "icons/cornerDownLeft.svg",
            Icon::Plug => "icons/plug.svg",
            Icon::ChevronLeft => "icons/chevronLeft.svg",
            Icon::Loader => "icons/loader.svg",
            Icon::Folder => "icons/folder.svg",
            Icon::Archive => "icons/archive.svg",
            Icon::ArchiveRestore => "icons/archiveRestore.svg",
            Icon::Book => "icons/book.svg",
            Icon::Sort => "icons/sort.svg",
            Icon::Paperclip => "icons/paperclip.svg",
            Icon::Sparkles => "icons/sparkles.svg",
            Icon::Spinner => "icons/spinner.svg",
            Icon::Circle => "icons/circle.svg",
            Icon::Logout => "icons/logout.svg",
            Icon::Logo => "icons/logo.svg",
            Icon::Phone => "icons/phone.svg",
            Icon::Eye => "icons/eye.svg",
            Icon::Github => "icons/github.svg",
            Icon::Cpu => "icons/cpu.svg",
            Icon::Memory => "icons/memory.svg",
            Icon::Disk => "icons/disk.svg",
            Icon::Maximize => "icons/maximize.svg",
            Icon::Minimize => "icons/minimize.svg",
            Icon::Pause => "icons/pause.svg",
            Icon::User => "icons/user.svg",
            Icon::Link => "icons/link.svg",
            Icon::More => "icons/more.svg",
        }
    }
}

pub fn icon(icon: Icon, size: f32, color: Hsla) -> gpui::Svg {
    svg().path(icon.path()).flex_none().size(px(size)).text_color(color)
}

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
    icon: Option<Icon>,
    variant: Variant,
    shortcut: Option<SharedString>,
    disabled: bool,
    danger: bool,
    small: bool,
    full: bool,
    on_click: Option<ClickHandler>,
}

pub fn button(id: impl Into<ElementId>, label: impl Into<SharedString>) -> Button {
    Button {
        id: id.into(),
        label: label.into(),
        icon: None,
        variant: Variant::Secondary,
        shortcut: None,
        disabled: false,
        danger: false,
        small: false,
        full: false,
        on_click: None,
    }
}

impl Button {
    pub fn primary(mut self) -> Self {
        self.variant = Variant::Primary;
        self
    }

    pub fn ghost(mut self) -> Self {
        self.variant = Variant::Ghost;
        self
    }

    pub fn danger(mut self, danger: bool) -> Self {
        self.danger = danger;
        self
    }

    pub fn icon(mut self, icon: Icon) -> Self {
        self.icon = Some(icon);
        self
    }

    pub fn small(mut self) -> Self {
        self.small = true;
        self
    }

    pub fn full_width(mut self) -> Self {
        self.full = true;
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
        let (bg, fg, border) = match (self.variant, self.danger) {
            (Variant::Primary, false) => (theme.accent, theme.accent_text, theme.accent),
            (Variant::Primary, true) => (theme.danger, gpui::white(), theme.danger),
            (Variant::Secondary, false) => (theme.control, theme.text, theme.border_strong),
            (Variant::Secondary, true) => (theme.control, theme.danger, theme.border_strong),
            (Variant::Ghost, false) => (gpui::transparent_black(), theme.muted, gpui::transparent_black()),
            (Variant::Ghost, true) => (gpui::transparent_black(), theme.danger, gpui::transparent_black()),
        };
        let height = if self.small { 24. } else { 28. };
        let disabled = self.disabled;
        let danger = self.danger;
        let variant = self.variant;
        let mut el = div()
            .id(self.id)
            .flex()
            .flex_none()
            .items_center()
            .justify_center()
            .gap_1p5()
            .h(px(height))
            .px(px(if self.small { 9. } else { 12. }))
            .rounded(px(if self.small { 6. } else { 8. }))
            .bg(bg)
            .text_color(fg)
            .text_size(px(if self.small { 12. } else { 13. }))
            .font_weight(FontWeight::MEDIUM)
            .whitespace_nowrap()
            .when(self.full, |d| d.w_full())
            .when(variant == Variant::Secondary, |d| d.border_1().border_color(border))
            .when_some(self.icon, |d, i| d.child(icon(i, if self.small { 13. } else { 14. }, fg)))
            .when(!self.label.is_empty(), |d| d.child(self.label))
            .when_some(self.shortcut, |el, keys| {
                el.child(
                    div()
                        .text_size(px(11.5))
                        .font_weight(FontWeight::NORMAL)
                        .text_color(if variant == Variant::Primary { fg.opacity(0.7) } else { theme.faint })
                        .child(keys),
                )
            });
        if disabled {
            el = el.opacity(0.45);
        } else {
            el = el.cursor_pointer().hover(move |s| match variant {
                Variant::Primary => s.opacity(0.85),
                Variant::Secondary => s.bg(theme.hover),
                Variant::Ghost if danger => s.bg(theme.hover),
                Variant::Ghost => s.bg(theme.hover).text_color(theme.text),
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

pub fn icon_button(id: impl Into<ElementId>, which: Icon, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let hover = theme.hover;
    let text = theme.text;
    div()
        .id(id.into())
        .flex_none()
        .size(px(28.))
        .flex()
        .items_center()
        .justify_center()
        .rounded(px(6.))
        .cursor_pointer()
        .text_color(theme.muted)
        .hover(move |s| s.bg(hover).text_color(text))
        .child(svg().path(which.path()).size(px(16.)).text_color(theme.muted))
}

pub fn picker(id: impl Into<ElementId>, which: Option<Icon>, label: impl Into<SharedString>, shortcut: &str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let keys: SharedString = shortcut_label(shortcut).into();
    let selected = theme.selected;
    div()
        .id(id.into())
        .h(px(26.))
        .px_2()
        .flex()
        .items_center()
        .gap_1p5()
        .rounded(px(7.))
        .bg(theme.field)
        .cursor_pointer()
        .hover(move |s| s.bg(selected))
        .text_size(px(12.5))
        .text_color(theme.muted)
        .when_some(which, |d, which| d.child(svg().path(which.path()).size(px(13.)).text_color(theme.muted)))
        .child(label.into())
        .child(svg().path(Icon::ChevronDown.path()).size(px(11.)).text_color(theme.faint))
        .when(!shortcut.is_empty(), |d| d.child(div().text_size(px(11.)).text_color(theme.faint).child(keys)))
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
        .bg(theme.field)
        .text_size(px(11.))
        .text_color(theme.muted)
        .child(shortcut_label(keys))
}

pub fn chip(label: impl Into<SharedString>, color: Hsla) -> impl IntoElement {
    div()
        .flex_none()
        .flex()
        .items_center()
        .gap_1p5()
        .text_size(px(12.))
        .text_color(color)
        .child(div().flex_none().size(px(6.)).rounded_full().bg(color))
        .child(label.into())
}

pub fn dot(color: Hsla) -> impl IntoElement {
    div().flex_none().size(px(7.)).rounded_full().bg(color)
}

pub fn section_label(label: impl Into<SharedString>, cx: &App) -> impl IntoElement {
    div()
        .text_size(px(11.5))
        .font_weight(FontWeight::MEDIUM)
        .text_color(cx.theme().faint)
        .child(label.into())
}

pub fn group_title(label: impl Into<SharedString>, cx: &App) -> impl IntoElement {
    div()
        .text_size(px(12.))
        .font_weight(FontWeight::MEDIUM)
        .text_color(cx.theme().muted)
        .child(label.into())
}

pub fn grouped(theme: &Theme) -> gpui::Div {
    div()
        .w_full()
        .rounded(px(10.))
        .bg(theme.surface)
        .border_1()
        .border_color(theme.border)
        .flex()
        .flex_col()
        .overflow_hidden()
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
        .gap_1p5()
        .p_8()
        .child(div().text_size(px(17.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title.into()))
        .child(div().max_w(px(380.)).text_center().text_size(px(13.)).line_height(px(19.)).text_color(theme.muted).child(detail.into()))
        .when_some(action, |el, action| el.child(div().pt_3().child(action)))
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

pub fn split_path_tail(path: &str) -> (&str, &str) {
    let search_end = path.char_indices().last().map(|(index, _)| index).unwrap_or(0);
    match path[..search_end].rfind('/') {
        Some(cut) if cut >= 3 => (&path[..=cut], &path[cut + 1..]),
        _ => ("", path),
    }
}

pub fn short_path(path: &str) -> String {
    match path.strip_prefix("/home/") {
        Some(rest) => match rest.find('/') {
            Some(slash) => format!("~{}", &rest[slash..]),
            None => "~".to_string(),
        },
        None => path.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::split_path_tail;

    #[test]
    fn keeps_the_last_folder_whole_and_leaves_short_paths_in_one_piece() {
        assert_eq!(split_path_tail("~/us-stress/deep/project"), ("~/us-stress/deep/", "project"));
        assert_eq!(split_path_tail("~/a/x"), ("~/a/", "x"));
        assert_eq!(split_path_tail("~/project/"), ("", "~/project/"));
        assert_eq!(split_path_tail("~/ent"), ("", "~/ent"));
        assert_eq!(split_path_tail("/tmp"), ("", "/tmp"));
        assert_eq!(split_path_tail("~"), ("", "~"));
        assert_eq!(split_path_tail(""), ("", ""));
        assert_eq!(split_path_tail("/srv/app/web"), ("/srv/app/", "web"));
        assert_eq!(split_path_tail("~/proj/日本"), ("~/proj/", "日本"));
    }
}
