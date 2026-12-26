use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::{Arc, Mutex, OnceLock};
use std::time::{Duration, Instant};

use gpui::{Focusable, AnyElement, Context, ExternalPaths, FontWeight, ImageSource, PathPromptOptions, SharedString, Window, div, img, prelude::*, px};
use serde_json::json;

use super::SessionView;
use super::kit;
use crate::api::{self, SlashCommand};
use crate::input::{InputEvent, Pasted};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};

const MAX_ATTACHMENT_BYTES: u64 = 50 << 20;
const MESSAGE_LIMIT_BYTES: usize = 100 << 10;
const ESCAPE_AFTER_FOCUS_GRACE: Duration = Duration::from_millis(600);

static DRAFTS: OnceLock<Mutex<HashMap<String, String>>> = OnceLock::new();

fn drafts() -> std::sync::MutexGuard<'static, HashMap<String, String>> {
    DRAFTS.get_or_init(|| Mutex::new(HashMap::new())).lock().unwrap_or_else(|e| e.into_inner())
}

pub fn read_draft(session_id: &str) -> String {
    drafts().get(session_id).cloned().unwrap_or_default()
}

fn write_draft(session_id: &str, text: &str) {
    let mut drafts = drafts();
    if text.is_empty() {
        drafts.remove(session_id);
    } else {
        drafts.insert(session_id.to_string(), text.to_string());
    }
}

#[derive(Clone)]
enum Source {
    Path(PathBuf),
    Bytes(Arc<Vec<u8>>),
}

#[derive(Clone, PartialEq)]
enum Status {
    Uploading,
    Ready(String),
    Failed(String),
}

#[derive(Clone)]
struct Attachment {
    id: u64,
    name: String,
    size: u64,
    source: Source,
    preview: Option<ImageSource>,
    status: Status,
}

pub struct ComposeState {
    attachments: Vec<Attachment>,
    next_id: u64,
    recall: Option<usize>,
    recalling: bool,
    pub keys_open: bool,
    commands: Option<Vec<SlashCommand>>,
    loading_commands: bool,
    menu_index: usize,
    menu_dismissed_for: Option<String>,
    stopping: bool,
    stopping_slow: bool,
    send_when_ready: Option<&'static str>,
    pub dragging: bool,
    pub focus_arrived_at: Option<Instant>,
}

impl ComposeState {
    pub fn new() -> Self {
        Self {
            attachments: Vec::new(),
            next_id: 0,
            recall: None,
            recalling: false,
            keys_open: false,
            commands: None,
            loading_commands: false,
            menu_index: 0,
            menu_dismissed_for: None,
            stopping: false,
            stopping_slow: false,
            send_when_ready: None,
            dragging: false,
            focus_arrived_at: None,
        }
    }
}

fn is_image_name(name: &str) -> bool {
    let lower = name.to_lowercase();
    [".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp"].iter().any(|ext| lower.ends_with(ext))
}

fn extension_of(name: &str) -> String {
    match name.rfind('.') {
        Some(dot) if dot > 0 => name[dot + 1..].chars().take(4).collect::<String>().to_uppercase(),
        _ => "FILE".into(),
    }
}

fn format_bytes(size: u64) -> String {
    if size < 1024 {
        format!("{size} B")
    } else if size < 1 << 20 {
        format!("{:.0} KB", size as f64 / 1024.)
    } else {
        format!("{:.1} MB", size as f64 / (1 << 20) as f64)
    }
}

pub fn slash_query(text: &str) -> Option<String> {
    let rest = text.strip_prefix('/')?;
    rest.chars().all(|c| c.is_alphanumeric() || matches!(c, '_' | ':' | '.' | '-')).then(|| rest.to_lowercase())
}

pub fn match_commands(commands: &[SlashCommand], query: &str) -> Vec<SlashCommand> {
    let (mut starts, mut contains, mut described) = (Vec::new(), Vec::new(), Vec::new());
    for command in commands {
        let name = command.name.to_lowercase();
        if name.starts_with(query) {
            starts.push(command.clone());
        } else if name.contains(query) {
            contains.push(command.clone());
        } else if query.len() > 2 && command.description.to_lowercase().contains(query) {
            described.push(command.clone());
        }
    }
    starts.into_iter().chain(contains).chain(described).take(50).collect()
}

fn image_format(name: &str) -> Option<gpui::ImageFormat> {
    let lower = name.to_lowercase();
    Some(if lower.ends_with(".png") {
        gpui::ImageFormat::Png
    } else if lower.ends_with(".jpg") || lower.ends_with(".jpeg") {
        gpui::ImageFormat::Jpeg
    } else if lower.ends_with(".gif") {
        gpui::ImageFormat::Gif
    } else if lower.ends_with(".webp") {
        gpui::ImageFormat::Webp
    } else {
        return None;
    })
}

fn pasted_name(format: gpui::ImageFormat) -> String {
    let extension = match format {
        gpui::ImageFormat::Jpeg => "jpg",
        gpui::ImageFormat::Gif => "gif",
        gpui::ImageFormat::Webp => "webp",
        gpui::ImageFormat::Bmp => "bmp",
        _ => "png",
    };
    let stamp = crate::time::now_nanos() / 1_000_000_000;
    format!("pasted-{stamp}.{extension}")
}

impl SessionView {
    pub(super) fn busy_for_composer(&self) -> bool {
        let turn = self.turn();
        turn.working || turn.waiting
    }

    pub(super) fn stoppable(&self) -> bool {
        !self.asking_before_start()
    }

    pub(super) fn history(&self) -> Vec<String> {
        self.events
            .iter()
            .filter(|e| e.kind == "user" && !e.text.trim().is_empty())
            .map(|e| e.text.trim().to_string())
            .chain(self.sending.iter().map(|(t, _)| t.to_string()))
            .collect()
    }

    fn menu_matches(&mut self, cx: &mut Context<Self>) -> Option<Vec<SlashCommand>> {
        let text = self.composer.read(cx).text().to_string();
        let query = slash_query(&text)?;
        if self.compose.menu_dismissed_for.as_deref() == Some(text.as_str()) {
            return None;
        }
        match &self.compose.commands {
            Some(commands) => Some(match_commands(commands, &query)),
            None => {
                self.load_commands(cx);
                Some(Vec::new())
            }
        }
    }

    fn load_commands(&mut self, cx: &mut Context<Self>) {
        if self.compose.commands.is_some() || self.compose.loading_commands {
            return;
        }
        let Some(client) = self.client.clone() else { return };
        self.compose.loading_commands = true;
        let cwd = self.last_session.as_ref().map(|s| s.cwd.clone()).unwrap_or_default();
        let query = if cwd.is_empty() { String::new() } else { format!("?cwd={}", api::escape(&cwd)) };
        let path = format!("{}/commands{query}", api::sandbox_path(&self.sandbox_id));
        let task = cx.background_executor().spawn(async move { client.get::<Option<Vec<SlashCommand>>>(&path) });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.compose.loading_commands = false;
                this.compose.commands = Some(result.ok().flatten().unwrap_or_default());
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn choose_command(&mut self, command: &SlashCommand, cx: &mut Context<Self>) {
        self.compose.menu_index = 0;
        let text = format!("/{} ", command.name);
        self.composer.update(cx, |input, cx| input.set_text(text, cx));
    }

    fn set_composer_text(&mut self, text: String, cx: &mut Context<Self>) {
        self.compose.recalling = true;
        self.composer.update(cx, |input, cx| input.set_text(text, cx));
        self.compose.recalling = false;
    }

    pub(super) fn on_composer_event(&mut self, _: &gpui::Entity<crate::input::TextInput>, event: &InputEvent, window: &mut Window, cx: &mut Context<Self>) {
        match event {
            InputEvent::Changed => {
                let text = self.composer.read(cx).text().to_string();
                write_draft(&self.session_id, &text);
                if !self.compose.recalling {
                    self.compose.recall = None;
                }
                self.compose.menu_index = 0;
                let menu = slash_query(&text).is_some() && self.compose.menu_dismissed_for.as_deref() != Some(text.as_str());
                self.composer.update(cx, |input, _| input.set_takes_tab(menu));
                let empty = text.trim().is_empty();
                if empty != self.composer_empty {
                    self.composer_empty = empty;
                }
                cx.notify();
            }
            InputEvent::Up | InputEvent::Down => {
                let up = matches!(event, InputEvent::Up);
                if let Some(matches) = self.menu_matches(cx).filter(|m| !m.is_empty()) {
                    let count = matches.len();
                    self.compose.menu_index = if up { (self.compose.menu_index + count - 1) % count } else { (self.compose.menu_index + 1) % count };
                    cx.notify();
                    return;
                }
                let history = self.history();
                let empty = self.composer.read(cx).text().is_empty();
                if up && (empty || self.compose.recall.is_some()) && !history.is_empty() {
                    let next = self.compose.recall.map(|r| (r + 1).min(history.len() - 1)).unwrap_or(0);
                    self.compose.recall = Some(next);
                    self.set_composer_text(history[history.len() - 1 - next].clone(), cx);
                } else if !up {
                    if let Some(current) = self.compose.recall {
                        if current == 0 {
                            self.compose.recall = None;
                            self.set_composer_text(String::new(), cx);
                        } else {
                            self.compose.recall = Some(current - 1);
                            self.set_composer_text(history[history.len() - current].clone(), cx);
                        }
                    }
                }
            }
            InputEvent::Tab => {
                if let Some(matches) = self.menu_matches(cx).filter(|m| !m.is_empty()) {
                    let chosen = matches[self.compose.menu_index.min(matches.len() - 1)].clone();
                    self.choose_command(&chosen, cx);
                }
            }
            InputEvent::Submit => {
                if let Some(matches) = self.menu_matches(cx).filter(|m| !m.is_empty()) {
                    let text = self.composer.read(cx).text().to_string();
                    let chosen = matches[self.compose.menu_index.min(matches.len() - 1)].clone();
                    let query = slash_query(&text).unwrap_or_default();
                    let picked = self.compose.menu_index > 0 || chosen.name.to_lowercase().contains(&query);
                    if picked && format!("/{}", chosen.name) != text {
                        self.choose_command(&chosen, cx);
                        return;
                    }
                }
                self.submit(window, cx);
            }
            InputEvent::SubmitInterrupt => self.send_with_mode(if self.stoppable() { "interrupt" } else { "queue" }, cx),
            InputEvent::Cancel => {
                let text = self.composer.read(cx).text().to_string();
                if self.menu_matches(cx).is_some_and(|m| !m.is_empty()) {
                    self.compose.menu_dismissed_for = Some(text);
                    self.composer.update(cx, |input, _| input.set_takes_tab(false));
                    cx.notify();
                    return;
                }
                if text.is_empty() && self.busy_for_composer() && self.stoppable() {
                    if self.compose.focus_arrived_at.is_none_or(|at| at.elapsed() >= ESCAPE_AFTER_FOCUS_GRACE) {
                        self.stop(cx);
                    }
                    return;
                }
                if text.is_empty() {
                    self.focus_handle.focus(window, cx);
                }
            }
            InputEvent::Pasted(Pasted::Image(image)) => {
                let name = pasted_name(image.format);
                let bytes = image.bytes.clone();
                self.attach_bytes(name, bytes, cx);
            }
            InputEvent::Pasted(Pasted::Paths(paths)) => self.attach_paths(paths.clone(), cx),
        }
    }

    pub(super) fn submit(&mut self, _: &mut Window, cx: &mut Context<Self>) {
        self.send_with_mode("queue", cx);
    }

    fn send_with_mode(&mut self, mode: &'static str, cx: &mut Context<Self>) {
        let typed = self.composer.read(cx).text().trim().to_string();
        if typed.is_empty() && self.compose.attachments.is_empty() {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        if self.compose.attachments.iter().any(|a| a.status == Status::Uploading) {
            self.compose.send_when_ready = Some(mode);
            cx.notify();
            return;
        }
        self.compose.send_when_ready = None;
        if let Some(failed) = self.compose.attachments.iter().find(|a| matches!(a.status, Status::Failed(_))) {
            let Status::Failed(error) = &failed.status else { return };
            let detail = if failed.size > MAX_ATTACHMENT_BYTES { format!("{} is larger than {}. Remove it to send.", failed.name, format_bytes(MAX_ATTACHMENT_BYTES)) } else { format!("{}: {error}", failed.name) };
            store.update(cx, |store, cx| store.toast("Could not attach files", Some(detail), true, cx));
            return;
        }
        let paths: Vec<String> = self.compose.attachments.iter().filter_map(|a| if let Status::Ready(path) = &a.status { Some(path.clone()) } else { None }).collect();
        let prompt = [typed.clone(), paths.join("\n")].into_iter().filter(|p| !p.is_empty()).collect::<Vec<_>>().join("\n\n");
        if prompt.len() > MESSAGE_LIMIT_BYTES {
            store.update(cx, |store, cx| store.toast("This message is too long to send", Some("Messages can be up to 100 KB. Attach long text as a file instead.".into()), true, cx));
            return;
        }
        let sent_attachments = std::mem::take(&mut self.compose.attachments);
        self.compose.recall = None;
        self.composer.update(cx, |c, cx| c.set_text("", cx));
        write_draft(&self.session_id, "");
        self.sending.push((prompt.clone().into(), Instant::now()));
        self.list_state.set_follow_mode(gpui::FollowMode::Tail);
        self.unseen = 0;
        cx.notify();
        let base = api::session_path(&self.sandbox_id, &self.session_id);
        let body_text = prompt.clone();
        let task = store.update(cx, |store, cx| {
            store.call(cx, move |c| {
                let key = format!("desktop-{}-{}", std::process::id(), crate::time::now_nanos());
                c.post_unit(&format!("{base}/messages"), json!({ "text": body_text, "mode": mode, "idempotencyKey": key }))
            })
        });
        let session_id = self.session_id.clone();
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if let Err(error) = result {
                    this.sending.retain(|(t, _)| t.as_ref() != prompt);
                    if this.session_id == session_id {
                        let since = this.composer.read(cx).text().trim().to_string();
                        let restored = [typed.clone(), since].into_iter().filter(|t| !t.is_empty()).collect::<Vec<_>>().join("\n\n");
                        this.set_composer_text(restored, cx);
                        if this.compose.attachments.is_empty() {
                            this.compose.attachments = sent_attachments;
                        }
                    }
                    if let Some(store) = this.store.clone() {
                        store.update(cx, |store, cx| store.fail("Could not send message", error, cx));
                    }
                } else if let Some(store) = this.store.clone() {
                    let sandbox_id = this.sandbox_id.clone();
                    store.update(cx, |store, cx| store.refresh_sessions(&sandbox_id, cx));
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        let created = Instant::now();
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(45)).await;
            this.update(cx, |this, cx| {
                this.sending.retain(|(_, at)| *at > created);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub(super) fn stop(&mut self, cx: &mut Context<Self>) {
        if self.compose.stopping {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        self.compose.stopping = true;
        self.compose.stopping_slow = false;
        cx.notify();
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_millis(300)).await;
            this.update(cx, |this, cx| {
                if this.compose.stopping {
                    this.compose.stopping_slow = true;
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
        let path = format!("{}/interrupt", api::session_path(&self.sandbox_id, &self.session_id));
        let task = store.update(cx, |store, cx| store.call(cx, move |c| c.post_unit(&path, json!({}))));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.compose.stopping = false;
                this.compose.stopping_slow = false;
                if let Some(store) = this.store.clone() {
                    let sandbox_id = this.sandbox_id.clone();
                    store.update(cx, |store, cx| match result {
                        Ok(()) => store.refresh_sessions(&sandbox_id, cx),
                        Err(error) => store.fail("Could not interrupt Claude", error, cx),
                    });
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn press_quick_key(&mut self, keys: Vec<String>, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let path = format!("{}/keys", api::session_path(&self.sandbox_id, &self.session_id));
        store.update(cx, |store, cx| store.act(cx, "Could not send the key", move |c| c.post_unit(&path, json!({ "keys": keys })), |_, _, _| {}));
    }

    pub(super) fn pick_files(&mut self, cx: &mut Context<Self>) {
        let receiver = cx.prompt_for_paths(PathPromptOptions { files: true, directories: false, multiple: true, prompt: Some("Attach".into()) });
        cx.spawn(async move |this, cx| {
            if let Ok(Ok(Some(paths))) = receiver.await {
                this.update(cx, |this, cx| this.attach_paths(paths, cx)).ok();
            }
        })
        .detach();
    }

    pub(super) fn attach_paths(&mut self, paths: Vec<PathBuf>, cx: &mut Context<Self>) {
        for path in paths.into_iter().filter(|p| p.is_file()) {
            let name = path.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_else(|| "file".into());
            let size = std::fs::metadata(&path).map(|m| m.len()).unwrap_or(0);
            let preview = (is_image_name(&name) && size <= MAX_ATTACHMENT_BYTES).then(|| ImageSource::from(path.clone()));
            self.add_attachment(name, size, Source::Path(path), preview, cx);
        }
    }

    fn attach_bytes(&mut self, name: String, bytes: Vec<u8>, cx: &mut Context<Self>) {
        let size = bytes.len() as u64;
        let preview = image_format(&name).map(|format| ImageSource::from(Arc::new(gpui::Image::from_bytes(format, bytes.clone()))));
        self.add_attachment(name, size, Source::Bytes(Arc::new(bytes)), preview, cx);
    }

    fn add_attachment(&mut self, name: String, size: u64, source: Source, preview: Option<ImageSource>, cx: &mut Context<Self>) {
        self.compose.next_id += 1;
        let id = self.compose.next_id;
        let too_large = size > MAX_ATTACHMENT_BYTES;
        let status = if too_large { Status::Failed(format!("Larger than {}", format_bytes(MAX_ATTACHMENT_BYTES))) } else { Status::Uploading };
        self.compose.attachments.push(Attachment { id, name, size, source, preview, status });
        if !too_large {
            self.start_upload(id, cx);
        }
        cx.notify();
    }

    fn start_upload(&mut self, id: u64, cx: &mut Context<Self>) {
        let Some(client) = self.client.clone() else { return };
        let Some(item) = self.compose.attachments.iter_mut().find(|a| a.id == id) else { return };
        item.status = Status::Uploading;
        let (name, source) = (item.name.clone(), item.source.clone());
        let path = format!("{}/uploads?name={}", api::sandbox_path(&self.sandbox_id), api::escape(&name));
        let task = cx.background_executor().spawn(async move {
            let bytes = match source {
                Source::Path(file) => std::fs::read(&file).map_err(|e| e.to_string())?,
                Source::Bytes(bytes) => bytes.as_ref().clone(),
            };
            client.upload::<api::Upload>(&path, bytes).map(|u| u.path).map_err(|e| api::failure_message("Upload failed", &e))
        });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if let Some(item) = this.compose.attachments.iter_mut().find(|a| a.id == id) {
                    item.status = match result {
                        Ok(path) => Status::Ready(path),
                        Err(error) => Status::Failed(error),
                    };
                }
                if let Some(mode) = this.compose.send_when_ready {
                    if this.compose.attachments.iter().all(|a| a.status != Status::Uploading) {
                        this.send_with_mode(mode, cx);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn remove_attachment(&mut self, id: u64, cx: &mut Context<Self>) {
        self.compose.attachments.retain(|a| a.id != id);
        cx.notify();
    }

    pub(super) fn on_drop_paths(&mut self, paths: &ExternalPaths, cx: &mut Context<Self>) {
        self.compose.dragging = false;
        self.attach_paths(paths.paths().to_vec(), cx);
    }

    fn render_attachments(&self, theme: &Theme, cx: &mut Context<Self>) -> Option<AnyElement> {
        if self.compose.attachments.is_empty() {
            return None;
        }
        let items = self.compose.attachments.iter().map(|item| {
            let id = item.id;
            let failed = matches!(item.status, Status::Failed(_));
            let uploading = item.status == Status::Uploading;
            let title = match &item.status {
                Status::Failed(error) => format!("{}: {error}", item.name),
                Status::Uploading => format!("{}, uploading", item.name),
                Status::Ready(_) => item.name.clone(),
            };
            let body: AnyElement = match &item.preview {
                Some(preview) => img(preview.clone()).size(px(52.)).rounded(px(8.)).into_any_element(),
                None => div()
                    .h(px(52.))
                    .max_w(px(220.))
                    .px_2()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .flex_none()
                            .px_1()
                            .py_0p5()
                            .rounded(px(4.))
                            .bg(theme.accent_soft)
                            .text_size(px(10.))
                            .font_family(MONO_FONT)
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(theme.link)
                            .child(extension_of(&item.name)),
                    )
                    .child(
                        div()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child({
                                let (start, end) = split_attachment_name(&item.name);
                                div()
                                    .min_w_0()
                                    .flex()
                                    .text_size(px(12.))
                                    .text_color(theme.text)
                                    .child(div().min_w_0().truncate().child(start))
                                    .when(!end.is_empty(), |d| d.child(div().flex_none().whitespace_nowrap().child(end)))
                            })
                            .child(div().truncate().text_size(px(11.)).text_color(if failed { theme.danger } else { theme.faint }).child(match &item.status {
                                Status::Failed(error) => error.clone(),
                                _ => format_bytes(item.size),
                            })),
                    )
                    .into_any_element(),
            };
            let hover = theme.hover;
            div()
                .id(("attachment", id as usize))
                .relative()
                .flex_none()
                .rounded(px(9.))
                .border_1()
                .border_color(if failed { theme.danger } else { theme.border_strong })
                .bg(theme.app)
                .when(uploading, |d| d.opacity(0.6))
                .tooltip(kit::tip(if failed { format!("{title}. Click to retry.") } else { title }))
                .when(failed && item.size <= MAX_ATTACHMENT_BYTES, |d| d.cursor_pointer().on_click(cx.listener(move |this, _, _, cx| this.start_upload(id, cx))))
                .child(body)
                .child(
                    div()
                        .id(("attachment-remove", id as usize))
                        .absolute()
                        .top(px(-6.))
                        .right(px(-6.))
                        .size(px(18.))
                        .rounded_full()
                        .bg(theme.elevated)
                        .border_1()
                        .border_color(theme.border_strong)
                        .flex()
                        .items_center()
                        .justify_center()
                        .cursor_pointer()
                        .hover(move |s| s.bg(hover))
                        .tooltip(kit::tip("Remove"))
                        .child(kit::glyph("x", 10., theme.muted))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            cx.stop_propagation();
                            this.remove_attachment(id, cx)
                        })),
                )
        });
        Some(div().flex().flex_wrap().gap_2().pt_1().pr_1().children(items).into_any_element())
    }

    pub(super) fn render_composer(&mut self, window: &mut Window, cx: &mut Context<Self>, queued: usize) -> AnyElement {
        let theme = *cx.theme();
        let sandbox = self.store.as_ref().and_then(|s| s.read(cx).sandbox(&self.sandbox_id).cloned());
        if sandbox.as_ref().is_some_and(|s| s.access == "view") {
            let owner = sandbox.as_ref().map(|s| s.owner.clone()).filter(|o| !o.is_empty()).unwrap_or_else(|| "the owner".into());
            return div()
                .w_full()
                .flex()
                .items_center()
                .gap_2()
                .px_3()
                .py_2p5()
                .rounded(px(10.))
                .border_1()
                .border_color(theme.border)
                .bg(theme.surface)
                .text_size(px(13.))
                .text_color(theme.muted)
                .child(kit::glyph("eye", 14., theme.muted))
                .child(format!("You can watch this session. Ask {owner} for use access to message Claude."))
                .into_any_element();
        }
        let busy = self.busy_for_composer();
        let placeholder = if queued > 0 {
            format!("{queued} queued · add another…")
        } else if busy {
            "Queue a message…".to_string()
        } else {
            "Message Claude…".to_string()
        };
        self.composer.update(cx, |input, cx| input.set_placeholder(placeholder, cx));
        let focused = self.composer.read(cx).focus_handle(cx).is_focused(window);
        let has_text = !self.composer.read(cx).text().trim().is_empty() || !self.compose.attachments.is_empty();
        let uploading = self.compose.send_when_ready.is_some();
        let matches = self.menu_matches(cx);
        let mut column = div().w_full().flex().flex_col().gap_1p5();
        if let Some(matches) = matches {
            let active = if matches.is_empty() { None } else { Some(self.compose.menu_index.min(matches.len() - 1)) };
            let menu = if matches.is_empty() {
                div()
                    .px_3()
                    .py_2()
                    .text_size(px(12.5))
                    .text_color(theme.faint)
                    .child(if self.compose.commands.is_some() { "No matching command. Send it anyway to let Claude Code decide." } else { "Loading commands…" })
                    .into_any_element()
            } else {
                div()
                    .id("slash-menu-list")
                    .max_h(px(260.))
                    .overflow_y_scroll()
                    .flex()
                    .flex_col()
                    .children(matches.into_iter().enumerate().map(|(i, command)| {
                        let hover = theme.hover;
                        let chosen = command.clone();
                        div()
                            .id(("slash-option", i))
                            .flex()
                            .items_baseline()
                            .gap_2()
                            .px_3()
                            .py_1p5()
                            .when(Some(i) == active, |d| d.bg(theme.selected))
                            .cursor_pointer()
                            .hover(move |s| s.bg(hover))
                            .child(div().flex_none().font_family(MONO_FONT).text_size(px(12.5)).text_color(theme.text).child(format!("/{}", command.name)))
                            .when(command.source != "built-in" && !command.source.is_empty(), |d| d.child(div().flex_none().text_size(px(11.)).text_color(theme.faint).child(command.source.clone())))
                            .when(!command.description.is_empty(), |d| d.child(div().flex_1().min_w_0().truncate().text_size(px(12.)).text_color(theme.muted).child(command.description.clone())))
                            .on_click(cx.listener(move |this, _, window, cx| {
                                this.choose_command(&chosen, cx);
                                this.focus_composer(window, cx);
                            }))
                    }))
                    .into_any_element()
            };
            column = column.child(div().rounded(px(10.)).border_1().border_color(theme.border_strong).bg(theme.elevated).shadow_md().py_1().child(menu));
        }
        if self.compose.keys_open {
            let keys: [(&str, &str, &str); 7] = [
                ("Esc", "Escape", "Interrupt or cancel"),
                ("↑", "Up", "Move selection up"),
                ("↓", "Down", "Move selection down"),
                ("Enter", "Enter", "Confirm"),
                ("1", "1", "Choose option 1 (usually Yes)"),
                ("2", "2", "Choose option 2"),
                ("3", "3", "Choose option 3 (usually No)"),
            ];
            column = column.child(
                div()
                    .flex()
                    .flex_wrap()
                    .items_center()
                    .gap_1p5()
                    .child(div().text_size(px(12.)).text_color(theme.faint).mr_1().child("Send key"))
                    .children(keys.into_iter().map(|(label, key, title)| {
                        let key = key.to_string();
                        kit::quick_key(SharedString::from(format!("quick-key-{label}")), label, false, &theme)
                            .tooltip(kit::tip(title))
                            .on_click(cx.listener(move |this, _, _, cx| this.press_quick_key(vec![key.clone()], cx)))
                    })),
            );
        }
        let dragging = self.compose.dragging;
        let stopping = self.compose.stopping && self.compose.stopping_slow;
        let keys_open = self.compose.keys_open;
        let tool = |id: &'static str, icon: &'static str, active: bool, theme: &Theme| {
            let (hover, color) = (theme.hover, if active { theme.text } else { theme.muted });
            div()
                .id(id)
                .flex_none()
                .size(px(28.))
                .rounded(px(7.))
                .flex()
                .items_center()
                .justify_center()
                .when(active, |d| d.bg(theme.selected))
                .cursor_pointer()
                .hover(move |s| s.bg(hover))
                .child(kit::glyph(icon, 16., color))
        };
        let send_ready = has_text && !uploading;
        let actions = div()
            .flex()
            .items_center()
            .gap_1()
            .child(tool("composer-attach", "paperclip", false, &theme).tooltip(kit::tip("Attach files or images (you can also paste or drop them)")).on_click(cx.listener(|this, _, _, cx| this.pick_files(cx))))
            .child(
                tool("composer-keys", "keyboard", keys_open, &theme)
                    .tooltip(kit::tip("Send a key to the terminal, for permission prompts and menus"))
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.compose.keys_open = !this.compose.keys_open;
                        cx.notify();
                    })),
            )
            .child(div().flex_1())
            .when(busy && self.stoppable(), |d| {
                d.child(
                    div()
                        .id("composer-stop")
                        .flex_none()
                        .size(px(28.))
                        .rounded_full()
                        .border_1()
                        .border_color(theme.border_strong)
                        .flex()
                        .items_center()
                        .justify_center()
                        .when(stopping, |d| d.opacity(0.5))
                        .when(!stopping, |d| d.cursor_pointer().hover(|s| s.opacity(0.8)))
                        .tooltip(kit::tip("Interrupt Claude (Esc)"))
                        .child(kit::glyph("stop", 12., theme.text))
                        .on_click(cx.listener(|this, _, _, cx| this.stop(cx))),
                )
            })
            .child(
                div()
                    .id("send")
                    .flex_none()
                    .size(px(28.))
                    .rounded_full()
                    .flex()
                    .items_center()
                    .justify_center()
                    .bg(if send_ready { theme.accent } else { theme.field })
                    .when(send_ready, |d| d.cursor_pointer().hover(|s| s.opacity(0.85)))
                    .tooltip(kit::tip(if busy { "Queue message (Enter)" } else { "Send (Enter)" }))
                    .child(if uploading { div().text_size(px(12.)).text_color(theme.faint).child("…").into_any_element() } else { kit::glyph("arrowUp", 15., if send_ready { theme.accent_text } else { theme.faint }).into_any_element() })
                    .on_click(cx.listener(|this, _, window, cx| this.submit(window, cx))),
            );
        let attachments = self.render_attachments(&theme, cx);
        column = column.child(
            div()
                .id("composer-box")
                .w_full()
                .rounded(px(14.))
                .border_1()
                .border_color(if dragging { theme.link } else if focused { theme.focus_ring } else { theme.border_strong })
                .bg(theme.surface)
                .shadow_xs()
                .px_3p5()
                .pt_3()
                .pb_2()
                .flex()
                .flex_col()
                .gap_2()
                .drag_over::<ExternalPaths>(|style, _, _, _| style.border_color(gpui::blue()))
                .on_drop(cx.listener(|this, paths: &ExternalPaths, _, cx| this.on_drop_paths(paths, cx)))
                .children(attachments)
                .child(div().min_h(px(24.)).text_size(px(14.)).line_height(px(20.)).text_color(theme.text).child(self.composer.clone()))
                .child(actions),
        );
        let mac = cfg!(target_os = "macos");
        let hint = |keys: Vec<&str>, text: &str, theme: &Theme| {
            div()
                .flex()
                .items_center()
                .gap_1()
                .children(keys.into_iter().map(|k| kit::key_cap(k.to_string(), theme)))
                .child(div().child(text.to_string()))
        };
        let mut hints = div().flex().flex_wrap().items_center().gap_x_3().gap_y_1().px_1().text_size(px(11.5)).text_color(theme.faint);
        hints = hints.child(hint(vec!["Enter"], if busy { "queue" } else { "send" }, &theme)).child(hint(vec!["Shift", "Enter"], "new line", &theme));
        if busy && self.stoppable() {
            hints = hints.child(hint(vec![if mac { "⌘" } else { "Ctrl" }, "Enter"], "interrupt and send", &theme)).child(hint(vec!["Esc"], "interrupt", &theme));
        } else {
            hints = hints.child(hint(vec!["↑"], "last message", &theme));
        }
        hints = hints.child(hint(vec!["/"], "focus", &theme));
        column.child(hints).into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn command(name: &str, description: &str) -> SlashCommand {
        SlashCommand { name: name.into(), description: description.into(), source: "built-in".into() }
    }

    #[test]
    fn matches_slash_commands_like_the_web() {
        assert_eq!(slash_query("/rev"), Some("rev".into()));
        assert_eq!(slash_query("/review now"), None);
        assert_eq!(slash_query("hello"), None);
        let commands = vec![command("review", ""), command("pr-review", ""), command("compact", "Clear history but review a summary")];
        let names: Vec<String> = match_commands(&commands, "rev").into_iter().map(|c| c.name).collect();
        assert_eq!(names, vec!["review", "pr-review", "compact"]);
    }

    #[test]
    fn keeps_the_end_of_a_long_attachment_name() {
        assert_eq!(split_attachment_name("notes.txt"), ("notes.txt".into(), String::new()));
        assert_eq!(split_attachment_name("Screenshot 2026-12-25 at 05.14.50.png"), ("Screenshot 2026-12-25 at ".into(), "05.14.50.png".into()));
    }

    #[test]
    fn keeps_drafts_per_session() {
        write_draft("a", "hello");
        write_draft("b", "");
        assert_eq!(read_draft("a"), "hello");
        assert_eq!(read_draft("b"), "");
        write_draft("a", "");
        assert_eq!(read_draft("a"), "");
    }
}

const KEPT_NAME_END: usize = 12;

fn split_attachment_name(name: &str) -> (String, String) {
    let chars: Vec<char> = name.chars().collect();
    if chars.len() <= KEPT_NAME_END + 4 {
        return (name.to_string(), String::new());
    }
    let split = chars.len() - KEPT_NAME_END;
    (chars[..split].iter().collect(), chars[split..].iter().collect())
}
