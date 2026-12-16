use std::collections::{HashMap, HashSet};
use std::rc::Rc;
use std::sync::Arc;
use std::time::Duration;

use gpui::{
    Animation, AnimationExt, AnyElement, AnyView, App, ClipboardItem, FontStyle, FontWeight, HighlightStyle, Hsla,
    InteractiveText, SharedString, StyledText, Transformation, UnderlineStyle, WeakEntity, Window, div, img, percentage,
    prelude::*, px, relative,
};
use serde::Deserialize;

use crate::api::Session;
use crate::markdown::{self, Align, Block, Inline, Span, TextKind};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
use crate::tool_format::{self as tf, DiffKind, SentFile, Status, TodoStatus, ToolKind};
use crate::transcript::SessionView;
use crate::ui::{self, Icon};

pub const MAX_RENDERED_OUTPUT: usize = 20_000;
pub const MAX_DIFF_LINES: usize = 200;
const INLINE_IMAGE_LIMIT: u64 = 15 * 1024 * 1024;

pub type LinkHandler = Rc<dyn Fn(&str, &mut Window, &mut App)>;

#[derive(Clone, Debug)]
pub enum ImageSource {
    Data { media_type: String, data: Arc<str> },
    Remote { path: String, media_type: String },
}

#[derive(Clone, Debug)]
pub struct ImageRef {
    pub key: SharedString,
    pub source: ImageSource,
    pub size: u64,
    pub deferred: bool,
    pub caption: Option<SharedString>,
}

pub enum Loaded {
    Loading,
    Ready { image: Arc<gpui::Image>, width: u32, height: u32 },
    Failed,
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct FileInfo {
    pub url: String,
    pub name: String,
    pub state: String,
    pub size: u64,
    pub content_type: String,
    pub sandbox_name: String,
}

pub enum FileLookup {
    Loading,
    Ready(FileInfo),
    Gone,
}

#[derive(Default)]
pub struct Media {
    pub images: HashMap<SharedString, Loaded>,
    pub files: HashMap<String, FileLookup>,
    pub requested: HashSet<SharedString>,
}

pub struct Lightbox {
    pub pictures: Vec<ImageRef>,
    pub index: usize,
}

pub struct ToolResult {
    pub text: SharedString,
    pub error: bool,
    pub truncated: bool,
    pub images: Vec<ImageRef>,
    pub blocks: Option<Vec<Block>>,
}

pub enum ToolBody {
    Bash { command: SharedString },
    Edits { diffs: Vec<Diff> },
    Write { diff: Option<Diff>, input: SharedString },
    Agent { prompt: SharedString },
    Plain { input: SharedString },
    Result,
}

pub struct Diff {
    pub lines: Vec<(DiffKind, SharedString)>,
    pub more: usize,
}

impl Diff {
    fn new(before: &str, after: &str) -> Self {
        let lines = tf::diff_lines(before, after);
        let more = lines.len().saturating_sub(MAX_DIFF_LINES);
        Self { lines: lines.into_iter().take(MAX_DIFF_LINES).map(|(k, t)| (k, t.into())).collect(), more }
    }
}

pub struct ToolEntry {
    pub tool: String,
    pub input: String,
    pub kind: ToolKind,
    pub phrase_running: SharedString,
    pub phrase_done: SharedString,
    pub phrase_error: SharedString,
    pub detail: SharedString,
    pub counts: Option<(usize, usize)>,
    pub body: Option<ToolBody>,
    pub result: Option<ToolResult>,
    pub expanded: bool,
}

impl ToolEntry {
    pub fn from_use(tool: &str, input: &str) -> Self {
        let kind = tf::tool_kind(tool);
        let phrase_done = tf::tool_phrase(tool, input, Status::Done);
        let counts = (kind == ToolKind::Edit).then(|| tf::parse_edits(tool, input)).flatten().map(|edits| {
            let mut counts = (0, 0);
            for (before, after) in &edits {
                for (k, _) in tf::diff_lines(before, after) {
                    match k {
                        DiffKind::Add => counts.0 += 1,
                        DiffKind::Del => counts.1 += 1,
                        DiffKind::Same => {}
                    }
                }
            }
            counts
        });
        Self {
            tool: tool.to_string(),
            input: input.to_string(),
            kind,
            phrase_running: tf::tool_phrase(tool, input, Status::Running).into(),
            phrase_error: if kind == ToolKind::Message { tf::tool_phrase(tool, input, Status::Error).into() } else { phrase_done.clone().into() },
            detail: tf::tool_detail(tool, input, "").into(),
            phrase_done: phrase_done.into(),
            counts,
            body: None,
            result: None,
            expanded: false,
        }
    }

    pub fn from_result(result: ToolResult) -> Self {
        let failed = result.error;
        Self {
            tool: String::new(),
            input: String::new(),
            kind: ToolKind::Other,
            phrase_running: if failed { "Error" } else { "Result" }.into(),
            phrase_done: if failed { "Error" } else { "Result" }.into(),
            phrase_error: "Error".into(),
            detail: tf::tool_summary(&result.text).into(),
            counts: None,
            body: Some(ToolBody::Result),
            result: Some(result),
            expanded: false,
        }
    }

    pub fn ensure_body(&mut self) {
        if self.body.is_some() {
            return;
        }
        let input = &self.input;
        self.body = Some(match self.kind {
            ToolKind::Bash if !tf::tool_command(input).is_empty() => ToolBody::Bash { command: tf::tool_command(input).into() },
            ToolKind::Edit => match tf::parse_edits(&self.tool, input) {
                Some(edits) => ToolBody::Edits { diffs: edits.iter().map(|(b, a)| Diff::new(b, a)).collect() },
                None => ToolBody::Plain { input: tf::pretty_input(input).into() },
            },
            ToolKind::Write => ToolBody::Write { diff: tf::write_content(input).map(|c| Diff::new("", &c)), input: tf::pretty_input(input).into() },
            ToolKind::Agent => ToolBody::Agent { prompt: tf::agent_prompt(input).into() },
            _ => ToolBody::Plain { input: tf::pretty_input(input).into() },
        });
    }

    pub fn status(&self, working: bool) -> Status {
        match &self.result {
            Some(r) if r.error => Status::Error,
            Some(_) => Status::Done,
            None if working => Status::Running,
            None => Status::Idle,
        }
    }

    pub fn phrase(&self, status: Status) -> SharedString {
        match status {
            Status::Running => self.phrase_running.clone(),
            Status::Error => self.phrase_error.clone(),
            _ => self.phrase_done.clone(),
        }
    }
}

pub struct UserItem {
    pub text: SharedString,
    pub files: Vec<SentFile>,
    pub from: Option<(Icon, SharedString)>,
    pub images: Vec<ImageRef>,
    pub time: Option<SharedString>,
    pub long: bool,
    pub show_all: bool,
}

pub struct Row<'a> {
    pub index: usize,
    pub theme: &'a Theme,
    pub view: WeakEntity<SessionView>,
    pub media: &'a Media,
    pub working: bool,
    pub sessions: &'a [Session],
    pub sandbox_id: &'a str,
    pub links: LinkHandler,
}

pub struct TextTip(pub SharedString);

impl Render for TextTip {
    fn render(&mut self, _: &mut Window, cx: &mut gpui::Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        div()
            .max_w(px(420.))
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

pub fn tip(text: impl Into<SharedString>) -> impl Fn(&mut Window, &mut App) -> AnyView + 'static {
    let text = text.into();
    move |_, cx| cx.new(|_| TextTip(text.clone())).into()
}

pub fn spinner(id: impl Into<gpui::ElementId>, size: f32, color: Hsla) -> AnyElement {
    ui::icon(Icon::Loader, size, color)
        .with_animation(id.into(), Animation::new(Duration::from_millis(900)).repeat(), |svg, delta| {
            svg.with_transformation(Transformation::rotate(percentage(delta)))
        })
        .into_any_element()
}

pub fn copy_button(id: impl Into<gpui::ElementId>, text: SharedString, label: &'static str, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let hover = theme.hover;
    div()
        .id(id.into())
        .flex_none()
        .size(px(22.))
        .flex()
        .items_center()
        .justify_center()
        .rounded(px(6.))
        .cursor_pointer()
        .hover(move |s| s.bg(hover))
        .child(ui::icon(Icon::Copy, 13., theme.faint))
        .tooltip(tip(label))
        .on_click(move |_, _, cx| cx.write_to_clipboard(ClipboardItem::new_string(text.to_string())))
}

fn fit(width: u32, height: u32, max_w: f32, max_h: f32) -> (f32, f32) {
    let (w, h) = (width.max(1) as f32, height.max(1) as f32);
    let scale = (max_w / w).min(max_h / h).min(1.);
    ((w * scale).max(1.), (h * scale).max(1.))
}

pub fn image_strip(row: &Row, id: &str, images: &[ImageRef], small: bool, limit: Option<usize>) -> Option<AnyElement> {
    let shown: Vec<(usize, &ImageRef)> = match limit {
        Some(limit) if images.len() > limit => images.iter().enumerate().skip(images.len() - limit).collect(),
        _ => images.iter().enumerate().collect(),
    };
    if shown.is_empty() {
        return None;
    }
    let all: Rc<Vec<ImageRef>> = Rc::new(images.to_vec());
    Some(
        div()
            .flex()
            .flex_wrap()
            .gap_2()
            .children(shown.into_iter().map(|(position, image)| thumb(row, &format!("{id}-{position}"), image, all.clone(), position, small)))
            .into_any_element(),
    )
}

fn thumb(row: &Row, id: &str, image: &ImageRef, all: Rc<Vec<ImageRef>>, position: usize, small: bool) -> AnyElement {
    let theme = row.theme;
    let id: SharedString = format!("thumb-{}-{id}", row.index).into();
    let key = image.key.clone();
    let view = row.view.clone();
    let (max_w, max_h) = if small { (120., 72.) } else { (560., 320.) };
    let load_box = |label: SharedString, detail: Option<SharedString>, icon: Icon| {
        div()
            .id(id.clone())
            .flex()
            .flex_col()
            .items_center()
            .justify_center()
            .gap_1()
            .px_3()
            .min_w(px(if small { 60. } else { 220. }))
            .h(px(if small { 74. } else { 96. }))
            .rounded(px(8.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.field)
            .cursor_pointer()
            .hover(|s| s.bg(theme.hover))
            .child(ui::icon(icon, if small { 14. } else { 18. }, theme.muted))
            .child(div().text_size(px(12.5)).text_color(theme.text).child(label))
            .when_some(detail, |d, detail| d.child(div().text_size(px(11.5)).text_color(theme.faint).child(detail)))
    };
    match row.media.images.get(&image.key) {
        None if image.deferred && !row.media.requested.contains(&image.key) => {
            let label: SharedString = if small { tf::format_bytes(image.size).into() } else { "Load image".into() };
            let detail = (!small).then(|| SharedString::from(format!("{} · too large to preview automatically", tf::format_bytes(image.size))));
            load_box(label, detail, Icon::Download)
                .on_click(move |_, _, cx| {
                    cx.stop_propagation();
                    view.update(cx, |this, cx| this.load_image(key.clone(), cx)).ok();
                })
                .into_any_element()
        }
        Some(Loaded::Failed) => load_box("Could not load image".into(), (!small).then(|| "Click to retry".into()), Icon::Alert)
            .on_click(move |_, _, cx| {
                cx.stop_propagation();
                view.update(cx, |this, cx| this.retry_image(key.clone(), cx)).ok();
            })
            .into_any_element(),
        Some(Loaded::Ready { image: picture, width, height }) => {
            let (w, h) = fit(*width, *height, max_w, max_h);
            div()
                .id(id)
                .flex_none()
                .overflow_hidden()
                .rounded(px(8.))
                .border_1()
                .border_color(theme.border_strong)
                .bg(theme.field)
                .cursor_pointer()
                .hover(|s| s.border_color(theme.faint))
                .child(img(picture.clone()).w(px(w)).h(px(h)))
                .tooltip(tip("Open image"))
                .on_click(move |_, window, cx| {
                    cx.stop_propagation();
                    let pictures = all.to_vec();
                    view.update(cx, |this, cx| this.open_lightbox(pictures, position, window, cx)).ok();
                })
                .into_any_element()
        }
        _ => div()
            .flex_none()
            .w(px(if small { 72. } else { 200. }))
            .h(px(if small { 74. } else { 120. }))
            .rounded(px(8.))
            .border_1()
            .border_color(theme.border)
            .bg(theme.field)
            .flex()
            .items_center()
            .justify_center()
            .child(spinner(SharedString::from(format!("{id}-spin")), 14., theme.faint))
            .into_any_element(),
    }
}

pub fn status_mark(id: impl Into<gpui::ElementId>, status: Status, theme: &Theme, running_color: Hsla) -> Option<AnyElement> {
    match status {
        Status::Error => Some(ui::icon(Icon::Alert, 13., theme.danger).into_any_element()),
        Status::Done => Some(ui::icon(Icon::Check, 13., theme.success).into_any_element()),
        Status::Running => Some(spinner(id, 12., running_color)),
        Status::Idle => None,
    }
}

fn output_panel(id: SharedString, label: &'static str, text: &SharedString, error: bool, truncated: bool, theme: &Theme) -> AnyElement {
    let clipped = text.len() > MAX_RENDERED_OUTPUT;
    let shown: SharedString = if clipped {
        let mut end = MAX_RENDERED_OUTPUT;
        while !text.is_char_boundary(end) {
            end -= 1;
        }
        format!("{}\n…", &text[..end]).into()
    } else if text.is_empty() {
        " ".into()
    } else {
        text.clone()
    };
    let copy_label = match label {
        "Error" => "Copy error",
        "Input" => "Copy input",
        "Task" => "Copy task",
        _ => "Copy output",
    };
    div()
        .flex()
        .flex_col()
        .child(
            div()
                .flex()
                .items_center()
                .gap_1()
                .mb_1()
                .text_size(px(11.5))
                .font_weight(FontWeight::MEDIUM)
                .text_color(theme.faint)
                .child(label)
                .when(truncated || clipped, |d| d.child(div().font_weight(FontWeight::NORMAL).child("· truncated")))
                .child(div().flex_1())
                .child(copy_button(SharedString::from(format!("{id}-copy")), text.clone(), copy_label, theme)),
        )
        .child(
            div()
                .id(id)
                .max_h(px(320.))
                .overflow_y_scroll()
                .px_3()
                .py_2p5()
                .rounded(px(4.))
                .border_1()
                .border_color(if error { theme.danger.opacity(0.35) } else { theme.border })
                .bg(theme.app)
                .font_family(MONO_FONT)
                .text_size(px(12.))
                .line_height(px(18.))
                .text_color(if error { theme.danger } else { theme.text })
                .child(shown),
        )
        .into_any_element()
}

fn command_panel(id: SharedString, command: &SharedString, theme: &Theme) -> AnyElement {
    let console = gpui::Hsla::from(gpui::rgb(0x0d0d0f));
    let label: &'static str = "Copy command";
    div()
        .flex()
        .items_start()
        .gap_2()
        .px_3()
        .py_2()
        .rounded(px(4.))
        .bg(console)
        .border_1()
        .border_color(gpui::Hsla::from(gpui::rgba(0xffffff1f)))
        .font_family(MONO_FONT)
        .text_size(px(12.))
        .line_height(px(18.))
        .text_color(gpui::Hsla::from(gpui::rgb(0xededed)))
        .child(div().flex_none().text_color(gpui::Hsla::from(gpui::rgb(0x8a8a8f))).child("$"))
        .child(div().id(id.clone()).flex_1().min_w_0().max_h(px(200.)).overflow_y_scroll().child(command.clone()))
        .child(copy_button(SharedString::from(format!("{id}-copy")), command.clone(), label, theme))
        .into_any_element()
}

fn diff_panel(id: SharedString, diff: &Diff, theme: &Theme) -> AnyElement {
    div()
        .id(id)
        .max_h(px(360.))
        .overflow_y_scroll()
        .rounded(px(4.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.app)
        .font_family(MONO_FONT)
        .text_size(px(12.))
        .line_height(px(18.))
        .children(diff.lines.iter().map(|(kind, text)| {
            let (sign, bg, sign_color, color) = match kind {
                DiffKind::Add => ("+", theme.success.opacity(0.12), theme.success, theme.text),
                DiffKind::Del => ("−", theme.danger.opacity(0.11), theme.danger, theme.text),
                DiffKind::Same => (" ", gpui::transparent_black(), theme.faint, theme.faint),
            };
            div()
                .flex()
                .pr_2p5()
                .bg(bg)
                .child(div().flex_none().w(px(22.)).flex().justify_center().text_color(sign_color).child(sign))
                .child(div().flex_1().min_w_0().text_color(color).child(if text.is_empty() { SharedString::from(" ") } else { text.clone() }))
        }))
        .when(diff.more > 0, |d| {
            d.child(div().px_2p5().py_1().border_t_1().border_color(theme.border).text_color(theme.faint).child(format!("{} more lines", diff.more)))
        })
        .into_any_element()
}

fn tool_body(row: &Row, position: usize, entry: &ToolEntry, status: Status) -> AnyElement {
    let theme = row.theme;
    let base = format!("tool-{}-{position}", row.index);
    let id = |suffix: &str| SharedString::from(format!("{base}-{suffix}"));
    let failed = entry.result.as_ref().is_some_and(|r| r.error);
    let output = || -> Option<AnyElement> {
        match &entry.result {
            Some(result) if !result.text.is_empty() || result.images.is_empty() => {
                Some(output_panel(id("out"), if failed { "Error" } else { "Output" }, &result.text, failed, result.truncated, theme))
            }
            Some(_) => None,
            None => Some(
                div()
                    .text_size(px(12.5))
                    .text_color(theme.faint)
                    .child(if status == Status::Running { "Waiting for output…" } else { "No output recorded." })
                    .into_any_element(),
            ),
        }
    };
    let mut body = div().flex().flex_col().gap(px(10.)).p(px(10.)).border_t_1().border_color(theme.border);
    match &entry.body {
        Some(ToolBody::Bash { command }) => {
            body = body.child(command_panel(id("cmd"), command, theme)).children(output());
        }
        Some(ToolBody::Edits { diffs }) => {
            body = body.children(diffs.iter().enumerate().map(|(i, diff)| diff_panel(id(&format!("diff{i}")), diff, theme)));
            if failed {
                body = body.children(output());
            }
        }
        Some(ToolBody::Write { diff, input }) => {
            body = match diff {
                Some(diff) => body.child(diff_panel(id("diff"), diff, theme)),
                None if !input.is_empty() => body.child(output_panel(id("in"), "Input", input, false, false, theme)),
                None => body,
            };
            if failed {
                body = body.children(output());
            }
        }
        Some(ToolBody::Agent { prompt }) => {
            if !entry.input.is_empty() {
                body = body.child(output_panel(id("task"), "Task", prompt, false, false, theme));
            }
            body = match entry.result.as_ref().and_then(|r| r.blocks.as_ref()) {
                Some(blocks) => body.child(markdown_column(row, &format!("{base}-md"), blocks, 13.5)),
                None => body.children(output()),
            };
        }
        Some(ToolBody::Plain { input }) => {
            if !input.is_empty() {
                body = body.child(output_panel(id("in"), "Input", input, false, false, theme));
            }
            body = body.children(output());
        }
        Some(ToolBody::Result) | None => {
            if let Some(result) = &entry.result {
                body = body.child(output_panel(id("out"), if failed { "Error" } else { "Output" }, &result.text, failed, result.truncated, theme));
            }
        }
    }
    body.into_any_element()
}

pub fn tool_card(row: &Row, position: usize, entry: &ToolEntry, nested: bool) -> AnyElement {
    let theme = row.theme;
    let status = entry.status(row.working);
    let phrase = entry.phrase(status);
    let detail = if !entry.detail.is_empty() && phrase.to_lowercase().contains(&entry.detail.to_lowercase()) { SharedString::default() } else { entry.detail.clone() };
    let index = row.index;
    let view = row.view.clone();
    let error = status == Status::Error;
    let head = div()
        .id(SharedString::from(format!("tool-head-{index}-{position}")))
        .flex()
        .items_center()
        .gap_2()
        .min_h(px(34.))
        .px(px(10.))
        .py(px(6.))
        .cursor_pointer()
        .rounded(px(8.))
        .hover(|s| s.bg(theme.hover))
        .on_click(move |_, _, cx| {
            view.update(cx, |this, cx| this.toggle_entry(index, position, cx)).ok();
        })
        .child(ui::icon(if entry.expanded { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.faint))
        .child(ui::icon(tf::kind_icon(entry.kind), 14., theme.faint))
        .child(div().flex_none().max_w(relative(0.55)).truncate().text_size(px(13.)).text_color(if error { theme.danger } else { theme.muted }).child(phrase))
        .child(div().flex_1().min_w_0().truncate().font_family(MONO_FONT).text_size(px(11.5)).text_color(theme.faint).child(detail))
        .when_some(entry.counts, |d, (added, removed)| {
            d.child(
                div()
                    .flex_none()
                    .flex()
                    .gap(px(6.))
                    .font_family(MONO_FONT)
                    .text_size(px(11.5))
                    .child(div().text_color(theme.success).child(format!("+{added}")))
                    .child(div().text_color(theme.danger).child(format!("−{removed}"))),
            )
        })
        .children(status_mark(SharedString::from(format!("tool-spin-{index}-{position}")), status, theme, theme.faint));
    let images = entry.result.as_ref().map(|r| r.images.as_slice()).unwrap_or_default();
    let image_row = image_strip(row, &format!("t{position}"), images, false, None)
        .map(|strip| div().px(px(10.)).pt_2().pb(px(10.)).border_t_1().border_color(theme.border).child(strip));
    div()
        .w_full()
        .rounded(px(8.))
        .border_1()
        .border_color(if error { theme.danger.opacity(0.35) } else { theme.border })
        .bg(if error { theme.danger.opacity(0.05) } else if nested { theme.app } else { theme.surface })
        .flex()
        .flex_col()
        .child(head)
        .children(image_row)
        .when(entry.expanded, |d| d.child(tool_body(row, position, entry, status)))
        .into_any_element()
}

pub fn card_tool(row: &Row, entry: &ToolEntry, pending: bool) -> AnyElement {
    if entry.kind != ToolKind::Question || pending {
        return tool_card(row, usize::MAX, entry, false);
    }
    let theme = row.theme;
    let questions: Vec<String> = tf::parse_input(&entry.input)
        .and_then(|v| v.get("questions").and_then(|q| q.as_array()).cloned())
        .unwrap_or_default()
        .iter()
        .filter_map(|q| q.get("question").and_then(|q| q.as_str()).map(String::from))
        .collect();
    let muted = |label: &'static str| {
        div()
            .flex()
            .items_center()
            .gap_2()
            .px_3()
            .py_2()
            .rounded(px(8.))
            .border_1()
            .border_color(theme.border)
            .bg(theme.surface)
            .text_size(px(13.))
            .text_color(theme.muted)
            .child(ui::icon(Icon::Help, 14., theme.faint))
            .child(div().flex_none().child(label))
            .child(div().flex_1().min_w_0().truncate().text_color(theme.faint).child(questions.join(" · ")))
            .into_any_element()
    };
    let Some(result) = entry.result.as_ref() else { return muted("Question went unanswered") };
    if result.error {
        return muted("Question dismissed");
    }
    let answers = tf::parse_answers(&result.text);
    div()
        .w_full()
        .px_3()
        .py_2p5()
        .rounded(px(8.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .flex()
        .flex_col()
        .gap_1p5()
        .child(div().flex().items_center().gap_2().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(ui::icon(Icon::Check, 14., theme.success)).child("You answered"))
        .when(answers.is_empty(), |d| d.child(div().text_size(px(13.)).text_color(theme.muted).child(result.text.clone())))
        .children(answers.into_iter().map(|(question, answer)| {
            div()
                .flex()
                .flex_col()
                .text_size(px(13.))
                .child(div().text_color(theme.faint).child(question))
                .child(div().text_color(theme.text).child(answer))
        }))
        .into_any_element()
}

pub fn tool_group(row: &Row, entries: &[ToolEntry], expanded: bool) -> AnyElement {
    if entries.len() == 1 {
        return tool_card(row, 0, &entries[0], false);
    }
    let theme = row.theme;
    let statuses: Vec<Status> = entries.iter().map(|e| e.status(row.working)).collect();
    let running = statuses.contains(&Status::Running);
    let failures = statuses.iter().filter(|s| **s == Status::Error).count();
    let active = if running { statuses.iter().rposition(|s| *s == Status::Running).map(|i| entries[i].phrase_running.clone()) } else { None };
    let summary = tf::group_summary(entries.iter().filter(|e| !e.tool.is_empty()).map(|e| tf::GroupTool { tool: &e.tool, input: &e.input }));
    let index = row.index;
    let view = row.view.clone();
    let group_status = if running { Status::Running } else if failures > 0 { Status::Error } else { Status::Done };
    let head = div()
        .id(SharedString::from(format!("group-head-{index}")))
        .flex()
        .items_center()
        .gap_2()
        .min_h(px(34.))
        .px(px(10.))
        .py(px(6.))
        .rounded(px(8.))
        .cursor_pointer()
        .hover(|s| s.bg(theme.hover))
        .on_click(move |_, _, cx| {
            view.update(cx, |this, cx| this.toggle_group(index, cx)).ok();
        })
        .child(ui::icon(if expanded { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.faint))
        .child(div().flex_shrink(1.).min_w_0().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(summary))
        .when(failures > 0, |d| {
            d.child(
                div()
                    .flex_none()
                    .px(px(6.))
                    .rounded_full()
                    .bg(theme.danger.opacity(0.12))
                    .text_size(px(11.5))
                    .text_color(theme.danger)
                    .child(format!("{failures} failed")),
            )
        })
        .when_some(active.filter(|_| !expanded), |d, active| {
            d.child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.faint).child(active))
        })
        .child(div().flex_1())
        .children(status_mark(SharedString::from(format!("group-spin-{index}")), group_status, theme, theme.accent));
    let images: Vec<ImageRef> = entries.iter().filter_map(|e| e.result.as_ref()).flat_map(|r| r.images.iter().cloned()).collect();
    div()
        .w_full()
        .rounded(px(8.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .flex()
        .flex_col()
        .child(head)
        .when(!expanded, |d| {
            d.children(image_strip(row, "g", &images, true, Some(4)).map(|strip| div().px(px(10.)).pt_2().pb(px(10.)).border_t_1().border_color(theme.border).child(strip)))
        })
        .when(expanded, |d| {
            d.child(
                div()
                    .flex()
                    .flex_col()
                    .gap(px(6.))
                    .p_2()
                    .border_t_1()
                    .border_color(theme.border)
                    .children(entries.iter().enumerate().map(|(position, entry)| tool_card(row, position, entry, true))),
            )
        })
        .into_any_element()
}

pub fn plan_card(row: &Row, todos: &[(SharedString, TodoStatus)], latest: bool) -> AnyElement {
    let theme = row.theme;
    let done = todos.iter().filter(|(_, s)| *s == TodoStatus::Completed).count();
    if !latest {
        return div()
            .flex()
            .items_center()
            .gap(px(6.))
            .px(px(2.))
            .text_size(px(12.))
            .text_color(theme.faint)
            .child(ui::icon(Icon::ListChecks, 13., theme.faint))
            .child(format!("Updated plan · {done}/{} done", todos.len()))
            .into_any_element();
    }
    let fraction = if todos.is_empty() { 0. } else { done as f32 / todos.len() as f32 };
    div()
        .w_full()
        .px_3()
        .pt(px(10.))
        .pb_3()
        .rounded(px(10.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .flex()
        .flex_col()
        .gap_2()
        .child(
            div()
                .flex()
                .items_center()
                .gap_2()
                .text_color(theme.muted)
                .child(ui::icon(Icon::ListChecks, 14., theme.muted))
                .child(div().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Plan"))
                .child(div().font_family(MONO_FONT).text_size(px(12.)).text_color(theme.faint).child(format!("{done}/{}", todos.len())))
                .child(
                    div()
                        .flex_1()
                        .max_w(px(120.))
                        .h(px(3.))
                        .rounded(px(2.))
                        .overflow_hidden()
                        .bg(theme.field)
                        .child(div().h_full().w(relative(fraction)).bg(theme.success)),
                ),
        )
        .child(div().flex().flex_col().gap(px(5.)).children(todos.iter().enumerate().map(|(i, (text, status))| {
            let mark = div()
                .flex_none()
                .mt(px(2.))
                .size(px(16.))
                .rounded_full()
                .border(px(1.5))
                .flex()
                .items_center()
                .justify_center();
            let mark = match status {
                TodoStatus::Completed => mark.border_color(theme.success).bg(theme.success).child(ui::icon(Icon::Check, 11., theme.app)).into_any_element(),
                TodoStatus::InProgress => mark.border_color(theme.accent).child(spinner(SharedString::from(format!("plan-{}-{i}", row.index)), 11., theme.accent)).into_any_element(),
                TodoStatus::Pending => mark.border_color(theme.border_strong).into_any_element(),
            };
            div()
                .flex()
                .items_start()
                .gap(px(9.))
                .text_size(px(13.5))
                .line_height(px(19.5))
                .child(mark)
                .child(match status {
                    TodoStatus::Completed => {
                        let len = text.len();
                        StyledText::new(text.clone())
                            .with_highlights([(0..len, HighlightStyle { color: Some(theme.faint), strikethrough: Some(gpui::StrikethroughStyle { thickness: px(1.), color: Some(theme.border_strong) }), ..Default::default() })])
                            .into_any_element()
                    }
                    TodoStatus::InProgress => div().font_weight(FontWeight::MEDIUM).text_color(theme.text).child(text.clone()).into_any_element(),
                    TodoStatus::Pending => div().text_color(theme.text).child(text.clone()).into_any_element(),
                })
        })))
        .into_any_element()
}

pub fn notice(text: &SharedString, theme: &Theme) -> AnyElement {
    let mut shown = String::new();
    let mut highlights = Vec::new();
    for (i, part) in text.split('`').enumerate() {
        let start = shown.len();
        shown.push_str(part);
        if i % 2 == 1 {
            highlights.push((start..shown.len(), HighlightStyle { background_color: Some(theme.code_bg), color: Some(theme.muted), ..Default::default() }));
        }
    }
    if text.matches('`').count() % 2 == 1 {
        shown = text.to_string();
        highlights.clear();
    }
    div()
        .w_full()
        .flex()
        .justify_center()
        .px_4()
        .py(px(2.))
        .text_size(px(12.))
        .text_color(theme.faint)
        .child(div().text_center().child(StyledText::new(shown).with_highlights(highlights)))
        .into_any_element()
}

fn sent_attachments(row: &Row, files: &[SentFile]) -> AnyElement {
    let theme = row.theme;
    let pictures: Vec<ImageRef> = files.iter().filter(|f| tf::is_image_name(&f.name)).map(|f| upload_image(row.sandbox_id, f)).collect();
    let pictures = Rc::new(pictures);
    div()
        .flex()
        .flex_wrap()
        .justify_end()
        .gap_2()
        .children(files.iter().enumerate().map(|(i, file)| {
            if tf::is_image_name(&file.name) {
                let image = upload_image(row.sandbox_id, file);
                let position = pictures.iter().position(|p| p.key == image.key).unwrap_or(0);
                if !matches!(row.media.images.get(&image.key), Some(Loaded::Failed)) {
                    return thumb(row, &format!("up{i}"), &image, pictures.clone(), position, true);
                }
            }
            let (dir, name) = (file.dir.clone(), file.name.clone());
            let view = row.view.clone();
            div()
                .id(SharedString::from(format!("upload-{}-{i}", row.index)))
                .flex()
                .items_center()
                .gap_2()
                .pl_1p5()
                .pr_3()
                .py_1p5()
                .rounded(px(10.))
                .border_1()
                .border_color(theme.border)
                .bg(theme.surface)
                .cursor_pointer()
                .hover(|s| s.bg(theme.hover))
                .tooltip(tip(format!("Download {}", file.name)))
                .on_click(move |_, _, cx| {
                    view.update(cx, |this, cx| this.download_upload(dir.clone(), name.clone(), cx)).ok();
                })
                .child(
                    div()
                        .flex_none()
                        .size(px(32.))
                        .rounded(px(6.))
                        .bg(theme.field)
                        .flex()
                        .items_center()
                        .justify_center()
                        .font_family(MONO_FONT)
                        .text_size(px(9.5))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(theme.muted)
                        .child(tf::file_extension(&file.name)),
                )
                .child(
                    div()
                        .flex()
                        .flex_col()
                        .child(div().max_w(px(200.)).truncate().text_size(px(12.5)).text_color(theme.text).child(file.name.clone()))
                        .child(div().text_size(px(11.5)).text_color(theme.faint).child("Download")),
                )
                .into_any_element()
        }))
        .into_any_element()
}

pub fn upload_image(sandbox_id: &str, file: &SentFile) -> ImageRef {
    ImageRef {
        key: format!("upload:{}/{}", file.dir, file.name).into(),
        source: ImageSource::Remote {
            path: format!("{}/uploads/{}/{}", crate::api::sandbox_path(sandbox_id), file.dir, crate::api::escape(&file.name)),
            media_type: String::new(),
        },
        size: 0,
        deferred: false,
        caption: Some(file.name.clone().into()),
    }
}

pub fn user_message(row: &Row, item: &UserItem) -> AnyElement {
    let theme = row.theme;
    let index = row.index;
    let clamped = item.long && !item.show_all;
    let view = row.view.clone();
    div()
        .w_full()
        .flex()
        .flex_col()
        .items_end()
        .gap_1()
        .when_some(item.from.clone(), |d, (icon, label)| {
            d.child(
                div()
                    .flex()
                    .items_center()
                    .gap_1()
                    .pr_1()
                    .text_size(px(11.5))
                    .font_weight(FontWeight::MEDIUM)
                    .text_color(theme.faint)
                    .child(ui::icon(icon, 11., theme.faint))
                    .child(label),
            )
        })
        .children(image_strip(row, "u", &item.images, false, None))
        .when(!item.files.is_empty(), |d| d.child(sent_attachments(row, &item.files)))
        .when(!item.text.is_empty(), |d| {
            d.child(
                div()
                    .id(SharedString::from(format!("user-{index}")))
                    .min_w_0()
                    .max_w(px(640.))
                    .px(px(13.))
                    .py(px(9.))
                    .rounded_tl(px(16.))
                    .rounded_tr(px(16.))
                    .rounded_bl(px(16.))
                    .rounded_br(px(4.))
                    .bg(theme.user_bg)
                    .border_1()
                    .border_color(theme.border)
                    .text_size(px(14.5))
                    .line_height(px(21.5))
                    .text_color(theme.text)
                    .when(clamped, |d| d.line_clamp(12))
                    .when_some(item.time.clone(), |d, time| d.tooltip(tip(time)))
                    .child(item.text.clone()),
            )
        })
        .when(item.long, |d| {
            d.child(
                div()
                    .id(SharedString::from(format!("user-more-{index}")))
                    .px_1()
                    .text_size(px(12.))
                    .text_color(theme.link)
                    .cursor_pointer()
                    .hover(|s| s.underline())
                    .on_click(move |_, _, cx| {
                        view.update(cx, |this, cx| this.toggle_user(index, cx)).ok();
                    })
                    .child(if item.show_all { "Show less" } else { "Show more" }),
            )
        })
        .into_any_element()
}

pub fn assistant_message(row: &Row, raw: &SharedString, blocks: &[Block], time: Option<&SharedString>) -> AnyElement {
    let theme = row.theme;
    let group: SharedString = format!("assistant-{}", row.index).into();
    div()
        .id(SharedString::from(format!("assistant-wrap-{}", row.index)))
        .group(group.clone())
        .w_full()
        .flex()
        .flex_col()
        .when_some(time.cloned(), |d, time| d.tooltip(tip(time)))
        .child(markdown_column(row, &format!("md-{}", row.index), blocks, 14.5))
        .child(
            div()
                .flex()
                .mt(px(2.))
                .ml(px(-6.))
                .invisible()
                .group_hover(group, |s| s.visible())
                .child(copy_button(SharedString::from(format!("copy-assistant-{}", row.index)), raw.clone(), "Copy Claude's reply", theme)),
        )
        .into_any_element()
}

pub fn markdown_column(row: &Row, id: &str, blocks: &[Block], size: f32) -> AnyElement {
    div()
        .w_full()
        .flex()
        .flex_col()
        .gap(px(size * 0.65))
        .text_color(row.theme.text)
        .children(blocks.iter().enumerate().map(|(i, block)| markdown_block(&format!("{id}-{i}"), block, row.theme, size, Some(row))))
        .into_any_element()
}

fn highlight(span: Span, theme: &Theme) -> HighlightStyle {
    match span {
        Span::Bold => HighlightStyle { font_weight: Some(FontWeight::SEMIBOLD), ..Default::default() },
        Span::Italic => HighlightStyle { font_style: Some(FontStyle::Italic), ..Default::default() },
        Span::Code => HighlightStyle { background_color: Some(theme.code_bg), color: Some(theme.text), ..Default::default() },
        Span::Link => HighlightStyle {
            color: Some(theme.link),
            underline: Some(UnderlineStyle { thickness: px(1.), color: Some(theme.link.opacity(0.4)), wavy: false }),
            ..Default::default()
        },
    }
}

fn inline_text(id: &str, inline_text: &SharedString, spans: &[(std::ops::Range<usize>, Span)], links: &[(std::ops::Range<usize>, String)], theme: &Theme, handler: Option<LinkHandler>) -> AnyElement {
    let highlights: Vec<_> = spans.iter().map(|(range, span)| (range.clone(), highlight(*span, theme))).collect();
    let styled = StyledText::new(inline_text.clone()).with_highlights(highlights);
    if links.is_empty() {
        return styled.into_any_element();
    }
    let ranges: Vec<_> = links.iter().map(|(r, _)| r.clone()).collect();
    let urls: Vec<String> = links.iter().map(|(_, u)| u.clone()).collect();
    InteractiveText::new(SharedString::from(format!("{id}-links")), styled)
        .on_click(ranges, move |i, window, cx| {
            if let Some(url) = urls.get(i) {
                match &handler {
                    Some(handler) => handler(url, window, cx),
                    None => cx.open_url(url),
                }
            }
        })
        .into_any_element()
}

pub fn markdown_block(id: &str, block: &Block, theme: &Theme, size: f32, row: Option<&Row>) -> AnyElement {
    let handler = row.map(|r| r.links.clone());
    let line = size * 1.6;
    match block {
        Block::Text { kind, text, spans, links } => {
            let body = inline_text(id, text, spans, links, theme, handler);
            match kind {
                TextKind::Paragraph => div().text_size(px(size)).line_height(px(line)).child(body).into_any_element(),
                TextKind::Heading(level) => {
                    let heading = markdown::heading_size(*level);
                    div().pt(px(6.)).text_size(px(heading)).line_height(px(heading * 1.45)).font_weight(FontWeight::SEMIBOLD).child(body).into_any_element()
                }
                TextKind::Quote => div().pl_3().border_l_2().border_color(theme.border_strong).text_color(theme.muted).text_size(px(size)).line_height(px(line)).child(body).into_any_element(),
                TextKind::Item { depth, marker } => div()
                    .flex()
                    .pl(px(4. + *depth as f32 * 18.))
                    .text_size(px(size))
                    .line_height(px(line))
                    .child(div().flex_none().w(px(18.)).text_color(theme.faint).child(marker.clone()))
                    .child(div().flex_1().min_w_0().child(body))
                    .into_any_element(),
            }
        }
        Block::Code { lang, text } => {
            let group: SharedString = format!("{id}-code").into();
            div()
                .group(group.clone())
                .relative()
                .w_full()
                .rounded(px(10.))
                .bg(theme.code_bg)
                .border_1()
                .border_color(theme.border)
                .px_3p5()
                .py_2p5()
                .font_family(MONO_FONT)
                .text_size(px(12.))
                .line_height(px(18.))
                .text_color(theme.text)
                .child(text.clone())
                .child(
                    div()
                        .absolute()
                        .top(px(4.))
                        .right(px(4.))
                        .flex()
                        .items_center()
                        .gap_1()
                        .invisible()
                        .group_hover(group, |s| s.visible())
                        .when(!lang.is_empty(), |d| d.child(div().text_size(px(10.5)).text_color(theme.faint).child(lang.clone())))
                        .child(copy_button(SharedString::from(format!("{id}-copy")), text.clone(), "Copy code", theme).bg(theme.app)),
                )
                .into_any_element()
        }
        Block::Table { header, rows, align, weights } => {
            let cell = |key: String, inline: &Inline, column: usize, head: bool| {
                let width = weights.get(column).copied().unwrap_or(1.);
                let justify = align.get(column).copied().unwrap_or(Align::Left);
                div()
                    .w(relative(width))
                    .min_w_0()
                    .px_3()
                    .py(px(6.))
                    .flex()
                    .when(justify == Align::Center, |d| d.justify_center())
                    .when(justify == Align::Right, |d| d.justify_end())
                    .when(head, |d| d.font_weight(FontWeight::SEMIBOLD))
                    .child(inline_text(&key, &inline.text, &inline.spans, &inline.links, theme, handler.clone()))
            };
            div()
                .w_full()
                .rounded(px(8.))
                .border_1()
                .border_color(theme.border)
                .overflow_hidden()
                .text_size(px(13.5))
                .line_height(px(20.))
                .child(div().flex().bg(theme.surface).border_b_1().border_color(theme.border).children(header.iter().enumerate().map(|(c, inline)| cell(format!("{id}-h{c}"), inline, c, true))))
                .children(rows.iter().enumerate().map(|(r, cells)| {
                    div()
                        .flex()
                        .when(r + 1 < rows.len(), |d| d.border_b_1().border_color(theme.border))
                        .children(cells.iter().enumerate().map(|(c, inline)| cell(format!("{id}-r{r}c{c}"), inline, c, false)))
                }))
                .into_any_element()
        }
        Block::FileCard { token, name, href } => match row {
            Some(row) => file_card(row, id, token, name, href),
            None => inline_text(id, name, &[(0..name.len(), Span::Link)], &[(0..name.len(), href.clone())], theme, None),
        },
        Block::Session { sandbox, session_id, label } => match row {
            Some(row) => session_chip(row, id, sandbox, session_id, label.as_ref()),
            None => div().child(label.clone().unwrap_or_else(|| session_id.clone().into())).into_any_element(),
        },
        Block::Rule => div().h(px(1.)).w_full().bg(theme.border).into_any_element(),
    }
}

fn file_kind(info: &FileInfo) -> String {
    let extension = tf::file_extension(&info.name);
    let base = info.content_type.split(';').next().unwrap_or("").trim().to_lowercase();
    let kind = if base.starts_with("image/") {
        "image"
    } else if base.starts_with("video/") {
        "video"
    } else if base.starts_with("audio/") {
        "audio"
    } else {
        ""
    };
    match (kind, extension.is_empty()) {
        ("image", false) => format!("{extension} image"),
        ("image", true) => "Image".into(),
        ("video", false) => format!("{extension} video"),
        ("video", true) => "Video".into(),
        ("audio", false) => format!("{extension} audio"),
        ("audio", true) => "Audio".into(),
        (_, false) => format!("{extension} file"),
        _ if base.starts_with("text/") || base.ends_with("json") => "Text file".into(),
        _ => "File".into(),
    }
}

pub fn file_preview_image(href: &str, info: &FileInfo) -> Option<ImageRef> {
    let base = info.content_type.split(';').next().unwrap_or("").trim().to_lowercase();
    let previewable = ["image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp"].contains(&base.as_str());
    (info.state == "ready" && previewable && info.size <= INLINE_IMAGE_LIMIT).then(|| ImageRef {
        key: format!("file:{href}").into(),
        source: ImageSource::Remote { path: href.to_string(), media_type: base },
        size: info.size,
        deferred: false,
        caption: Some(info.name.clone().into()),
    })
}

fn file_card(row: &Row, id: &str, token: &str, name: &SharedString, href: &str) -> AnyElement {
    let theme = row.theme;
    let lookup = row.media.files.get(token);
    let info = match lookup {
        Some(FileLookup::Ready(info)) => Some(info),
        _ => None,
    };
    let shown_name: SharedString = info.map(|i| SharedString::from(i.name.clone())).unwrap_or_else(|| name.clone());
    let status: SharedString = match lookup {
        None | Some(FileLookup::Loading) => "Checking file…".into(),
        Some(FileLookup::Gone) => "Link expired or not found".into(),
        Some(FileLookup::Ready(info)) if info.state == "stopped" => format!("Sandbox {} is stopped", info.sandbox_name).into(),
        Some(FileLookup::Ready(info)) if info.state == "missing" => "No longer in the sandbox".into(),
        Some(FileLookup::Ready(info)) => format!("{} · {}", tf::format_bytes(info.size), file_kind(info)).into(),
    };
    let ready = info.is_some_and(|i| i.state == "ready");
    let preview = info.and_then(|i| file_preview_image(href, i));
    let extension = tf::file_extension(&shown_name);
    let (open_href, download_href) = (href.to_string(), href.to_string());
    let (view_open, view_download, view_image) = (row.view.clone(), row.view.clone(), row.view.clone());
    let preview_el = preview.and_then(|image| match row.media.images.get(&image.key) {
        Some(Loaded::Ready { image: picture, width, height }) => {
            let (w, h) = { let (w, h) = (*width.max(&1) as f32, *height.max(&1) as f32); let scale = (338. / w).min(220. / h); (w * scale, h * scale) };
            let pictures = vec![image.clone()];
            Some(
                div()
                    .id(SharedString::from(format!("{id}-preview")))
                    .w_full()
                    .h(px(220.))
                    .flex()
                    .items_center()
                    .justify_center()
                    .bg(theme.field)
                    .border_b_1()
                    .border_color(theme.border)
                    .cursor_pointer()
                    .child(img(picture.clone()).w(px(w)).h(px(h)))
                    .on_click(move |_, window, cx| {
                        view_image.update(cx, |this, cx| this.open_lightbox(pictures.clone(), 0, window, cx)).ok();
                    })
                    .into_any_element(),
            )
        }
        Some(Loaded::Failed) => None,
        _ => Some(div().w_full().h(px(220.)).bg(theme.field).border_b_1().border_color(theme.border).into_any_element()),
    });
    div()
        .w(px(340.))
        .max_w_full()
        .my_1()
        .overflow_hidden()
        .rounded(px(10.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .flex()
        .flex_col()
        .children(preview_el)
        .child(
            div()
                .flex()
                .items_center()
                .child(
                    div()
                        .id(SharedString::from(format!("{id}-open")))
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .items_center()
                        .gap(px(10.))
                        .px_3()
                        .py(px(10.))
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover))
                        .tooltip(tip("Open the file's page: preview, download and terminal command"))
                        .on_click(move |_, _, cx| {
                            view_open.update(cx, |this, cx| this.open_file(&open_href, false, cx)).ok();
                        })
                        .child(
                            div()
                                .relative()
                                .flex_none()
                                .size(px(32.))
                                .flex()
                                .items_center()
                                .justify_center()
                                .child(ui::icon(Icon::File, 26., theme.faint))
                                .when(!extension.is_empty(), |d| {
                                    d.child(
                                        div()
                                            .absolute()
                                            .bottom(px(3.))
                                            .left_0()
                                            .right_0()
                                            .flex()
                                            .justify_center()
                                            .font_family(MONO_FONT)
                                            .text_size(px(7.5))
                                            .font_weight(FontWeight::BOLD)
                                            .text_color(theme.muted)
                                            .child(extension.clone()),
                                    )
                                }),
                        )
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .flex_col()
                                .child(div().truncate().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(shown_name.clone()))
                                .child(div().truncate().text_size(px(12.)).text_color(theme.faint).child(status)),
                        ),
                )
                .when(ready, |d| {
                    d.child(
                        div()
                            .id(SharedString::from(format!("{id}-download")))
                            .flex_none()
                            .mr_2()
                            .size(px(30.))
                            .rounded(px(7.))
                            .flex()
                            .items_center()
                            .justify_center()
                            .cursor_pointer()
                            .hover(|s| s.bg(theme.hover))
                            .tooltip(tip("Download"))
                            .on_click(move |_, _, cx| {
                                view_download.update(cx, |this, cx| this.open_file(&download_href, true, cx)).ok();
                            })
                            .child(ui::icon(Icon::Download, 16., theme.muted)),
                    )
                }),
        )
        .into_any_element()
}

fn session_chip(row: &Row, id: &str, sandbox: &str, session_id: &str, label: Option<&SharedString>) -> AnyElement {
    let theme = row.theme;
    let found = row
        .sessions
        .iter()
        .find(|s| (s.id == session_id || (session_id.len() >= 8 && s.id.starts_with(session_id))) && (s.sandbox_name == sandbox || s.sandbox_id == sandbox))
        .or_else(|| row.sessions.iter().find(|s| s.id == session_id));
    let title: SharedString = match (label, found) {
        (Some(label), _) => label.clone(),
        (None, Some(session)) => session.display_title().lines().next().unwrap_or_default().to_string().into(),
        (None, None) => format!("Session {}", session_id.chars().take(8).collect::<String>()).into(),
    };
    let other_sandbox = found.is_some_and(|s| s.sandbox_id != row.sandbox_id);
    let sandbox_name: SharedString = found.map(|s| s.sandbox_name.clone()).unwrap_or_else(|| sandbox.to_string()).into();
    let state = found.filter(|s| !s.archived).map(|s| if s.running && (s.waiting || !s.sign_in.is_empty()) { Some((theme.warning, "Needs input")) } else if s.running && s.working { Some((theme.link, "Working")) } else { None }).flatten();
    let archived = found.is_some_and(|s| s.archived);
    let (sandbox, session_id) = (sandbox.to_string(), session_id.to_string());
    let view = row.view.clone();
    let hint: SharedString = match found {
        Some(session) => format!("{} · {}", if archived { "Archived" } else { state.map(|s| s.1).unwrap_or("Ready") }, session.sandbox_name).into(),
        None => "Open this session".into(),
    };
    div()
        .flex()
        .child(
            div()
                .id(SharedString::from(format!("{id}-session")))
                .flex()
                .items_center()
                .gap(px(6.))
                .max_w_full()
                .h(px(24.))
                .px_2()
                .rounded(px(7.))
                .border_1()
                .border_color(theme.border)
                .bg(theme.user_bg)
                .cursor_pointer()
                .hover(|s| s.border_color(theme.border_strong))
                .text_size(px(13.))
                .font_weight(FontWeight::MEDIUM)
                .text_color(theme.text)
                .tooltip(tip(hint))
                .on_click(move |_, _, cx| {
                    view.update(cx, |this, cx| this.open_session_link(&sandbox, &session_id, cx)).ok();
                })
                .child(ui::icon(Icon::Message, 13., theme.faint))
                .child(div().min_w_0().truncate().child(title))
                .when(other_sandbox, |d| d.child(div().flex_none().font_family(MONO_FONT).text_size(px(11.5)).text_color(theme.faint).child(sandbox_name)))
                .when_some(state, |d, (color, _)| d.child(ui::dot(color))),
        )
        .into_any_element()
}

pub fn lightbox_overlay(lightbox: &Lightbox, media: &Media, view: WeakEntity<SessionView>, focus: &gpui::FocusHandle, window: &Window) -> AnyElement {
    let Some(picture) = lightbox.pictures.get(lightbox.index) else { return div().into_any_element() };
    let count = lightbox.pictures.len();
    let viewport = window.viewport_size();
    let (max_w, max_h) = ((f32::from(viewport.width) - 140.).max(100.), (f32::from(viewport.height) - 120.).max(100.));
    let (content, size): (AnyElement, Option<String>) = match media.images.get(&picture.key) {
        Some(Loaded::Ready { image, width, height }) => {
            let (w, h) = fit(*width, *height, max_w, max_h);
            (img(image.clone()).w(px(w)).h(px(h)).into_any_element(), Some(format!("{width} × {height}")))
        }
        Some(Loaded::Failed) => (div().text_size(px(13.)).text_color(gpui::white()).child("Could not load image").into_any_element(), None),
        _ => (spinner("lightbox-spin", 20., gpui::white()), None),
    };
    let position = (count > 1).then(|| format!("{} / {count}", lightbox.index + 1));
    let caption: Vec<String> = [position, picture.caption.as_ref().map(|c| c.to_string()), size].into_iter().flatten().collect();
    let step_button = |id: &'static str, icon: Icon, delta: isize| {
        let view = view.clone();
        div()
            .id(id)
            .size(px(40.))
            .rounded_full()
            .flex()
            .items_center()
            .justify_center()
            .bg(gpui::Hsla::from(gpui::rgba(0xffffff1a)))
            .cursor_pointer()
            .hover(|s| s.bg(gpui::Hsla::from(gpui::rgba(0xffffff33))))
            .child(ui::icon(icon, 20., gpui::white()))
            .on_click(move |_, _, cx| {
                cx.stop_propagation();
                view.update(cx, |this, cx| this.step_lightbox(delta, cx)).ok();
            })
    };
    let (close_view, key_view) = (view.clone(), view.clone());
    div()
        .id("lightbox")
        .track_focus(focus)
        .absolute()
        .inset_0()
        .bg(gpui::Hsla::from(gpui::rgba(0x000000d9)))
        .flex()
        .flex_col()
        .items_center()
        .justify_center()
        .gap_3()
        .occlude()
        .on_key_down(move |event, _, cx| {
            let delta = match event.keystroke.key.as_str() {
                "left" => -1,
                "right" => 1,
                "escape" => 0,
                _ => return,
            };
            cx.stop_propagation();
            key_view
                .update(cx, |this, cx| if delta == 0 { this.close_lightbox(cx) } else { this.step_lightbox(delta, cx) })
                .ok();
        })
        .on_click(move |_, _, cx| {
            close_view.update(cx, |this, cx| this.close_lightbox(cx)).ok();
        })
        .child(content)
        .when(!caption.is_empty(), |d| d.child(div().flex().gap_3().text_size(px(12.5)).text_color(gpui::Hsla::from(gpui::rgba(0xffffffcc))).children(caption)))
        .when(count > 1, |d| {
            d.child(div().absolute().left_4().top_0().bottom_0().flex().items_center().child(step_button("lightbox-prev", Icon::ChevronLeft, -1)))
                .child(div().absolute().right_4().top_0().bottom_0().flex().items_center().child(step_button("lightbox-next", Icon::ChevronRight, 1)))
        })
        .child(div().absolute().top_4().right_4().child(step_button("lightbox-close", Icon::X, 0)))
        .into_any_element()
}

pub fn decode_dimensions(bytes: &[u8]) -> Option<(u32, u32)> {
    image::ImageReader::new(std::io::Cursor::new(bytes)).with_guessed_format().ok()?.into_dimensions().ok()
}

pub fn image_format(media_type: &str, bytes: &[u8]) -> Option<gpui::ImageFormat> {
    gpui::ImageFormat::from_mime_type(media_type).or_else(|| match image::guess_format(bytes).ok()? {
        image::ImageFormat::Png => Some(gpui::ImageFormat::Png),
        image::ImageFormat::Jpeg => Some(gpui::ImageFormat::Jpeg),
        image::ImageFormat::Gif => Some(gpui::ImageFormat::Gif),
        image::ImageFormat::WebP => Some(gpui::ImageFormat::Webp),
        image::ImageFormat::Bmp => Some(gpui::ImageFormat::Bmp),
        _ => None,
    })
}
