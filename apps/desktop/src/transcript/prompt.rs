use std::time::{Duration, Instant};

use gpui::{Focusable, AnyElement, Context, Entity, FontWeight, SharedString, Subscription, Task, div, prelude::*, px};
use serde_json::json;

use super::SessionView;
use super::format::{self, CardKind};
use super::kit;
use crate::api::{self, PromptOption, SessionEvent, SessionPrompt};
use crate::input::{InputEvent, TextInput};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};

const ANSWER_GRACE: Duration = Duration::from_secs(5);
const POLL_EVERY: Duration = Duration::from_millis(1500);
const SLOW_PROMPT: Duration = Duration::from_millis(300);
const EMPTY_PROMPT_REREADS: u32 = 4;
const EMPTY_PROMPT_REREAD: Duration = Duration::from_millis(400);

pub struct BannerState {
    pub prompt: Option<SessionPrompt>,
    loaded: bool,
    loading_since: Option<Instant>,
    answered: Option<(String, String, Instant)>,
    closed: bool,
    closes_at: Option<Instant>,
    typing: bool,
    sending: bool,
    pub typed: Entity<TextInput>,
    poll: Option<Task<()>>,
    empty_reads: u32,
    _subscription: Option<Subscription>,
}

impl BannerState {
    pub fn read(&self) -> bool {
        self.loaded
    }

    pub fn answered(&self) -> bool {
        self.answered.is_some()
    }

    pub fn new(cx: &mut Context<SessionView>) -> Self {
        let typed = cx.new(|cx| TextInput::new(cx, "Type your answer…"));
        let subscription = cx.subscribe(&typed, |this: &mut SessionView, _, event: &InputEvent, cx| match event {
            InputEvent::Submit => this.send_typed(cx),
            InputEvent::Changed => cx.notify(),
            InputEvent::Cancel => {
                this.banner.typing = false;
                cx.notify();
            }
            _ => {}
        });
        Self { prompt: None, loaded: false, loading_since: None, answered: None, closed: false, closes_at: None, typing: false, sending: false, typed, poll: None, empty_reads: 0, _subscription: Some(subscription) }
    }
}

fn shows_as_question_card(prompt: &SessionPrompt) -> bool {
    super::asks_question(prompt) && prompt.plan.trim().is_empty() && !prompt.options.iter().any(|option| is_checkbox_label(&option.label))
}

fn is_checkbox_label(label: &str) -> bool {
    let Some(rest) = label.strip_prefix('[') else { return false };
    let mut chars = rest.chars();
    match chars.next() {
        Some(']') => true,
        Some(_) => chars.next() == Some(']'),
        None => false,
    }
}

fn question_header(prompt: &SessionPrompt) -> String {
    prompt.title.strip_prefix("Ask · ").unwrap_or_default().to_string()
}

fn question_choices(options: Vec<PromptOption>) -> Vec<PromptOption> {
    options.into_iter().filter(|option| !option.typed() && !option.keys().iter().any(|key| key == "Escape")).collect()
}

fn rereads_an_empty_prompt(read_is_empty: bool, shown_is_empty: bool, has_tool: bool, empty_reads: u32) -> bool {
    read_is_empty && shown_is_empty && !has_tool && empty_reads < EMPTY_PROMPT_REREADS
}

fn option_keys(option: &PromptOption) -> Vec<String> {
    option.keys()
}

enum Mode {
    Input,
    Screen,
    Options,
}

impl SessionView {
    pub(super) fn signing_in(&self) -> bool {
        let session = self.last_session.as_ref();
        let flagged = session.is_some_and(|s| s.running && (!s.sign_in.is_empty() || !s.secret.is_empty()));
        flagged || self.current_activity().is_some_and(|a| matches!(format::card_kind(&a.tool), Some(CardKind::Login | CardKind::Connect | CardKind::Secret)))
    }

    pub(super) fn banner_wanted(&self) -> bool {
        let Some(session) = self.last_session.as_ref() else { return false };
        let waiting = session.running && !session.working && session.waiting;
        if !waiting || self.pending_question().is_some() {
            return false;
        }
        let by_card = self.signing_in() && self.current_activity().is_some_and(|a| matches!(format::card_kind(&a.tool), Some(CardKind::Login | CardKind::Connect | CardKind::Secret)));
        !by_card
    }

    pub(super) fn refresh_prompt(&mut self, cx: &mut Context<Self>) {
        if !self.banner_wanted() {
            if self.banner.poll.is_some() || self.banner.loaded {
                self.banner.poll = None;
                self.banner.loaded = false;
                self.banner.prompt = None;
                self.banner.answered = None;
                self.banner.closed = false;
                self.banner.typing = false;
                self.banner.empty_reads = 0;
                cx.notify();
            }
            return;
        }
        if self.banner.poll.is_some() {
            return;
        }
        if !self.banner.loaded {
            self.banner.loading_since = Some(Instant::now());
            cx.spawn(async move |this, cx| {
                cx.background_executor().timer(SLOW_PROMPT).await;
                this.update(cx, |_, cx| cx.notify()).ok();
            })
            .detach();
        }
        self.banner.poll = Some(cx.spawn(async move |this, cx| {
            loop {
                let Ok(Some(task)) = this.update(cx, |this, cx| this.fetch_prompt(cx)) else { break };
                task.await;
                let rereading = this.update(cx, |this, _| !this.banner.loaded).unwrap_or(false);
                cx.background_executor().timer(if rereading { EMPTY_PROMPT_REREAD } else { POLL_EVERY }).await;
                let wanted = this.update(cx, |this, _| this.banner_wanted()).unwrap_or(false);
                if !wanted {
                    this.update(cx, |this, cx| {
                        this.banner.poll = None;
                        this.refresh_prompt(cx);
                    })
                    .ok();
                    break;
                }
            }
        }));
    }

    pub(super) fn load_prompt(&mut self, cx: &mut Context<Self>) {
        if let Some(task) = self.fetch_prompt(cx) {
            task.detach();
        }
    }

    fn fetch_prompt(&mut self, cx: &mut Context<Self>) -> Option<Task<()>> {
        let client = self.client.clone()?;
        let path = format!("{}/prompt", api::session_path(&self.sandbox_id, &self.session_id));
        let task = cx.background_executor().spawn(async move { client.get::<Option<SessionPrompt>>(&path) });
        Some(cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if let Ok(next) = result {
                    let next = next.unwrap_or_default();
                    let read_is_empty = format::prompt_signature(Some(&next)).is_empty();
                    let shown_is_empty = format::prompt_signature(this.banner.prompt.as_ref()).is_empty();
                    if !this.banner.loaded && rereads_an_empty_prompt(read_is_empty, shown_is_empty, this.current_activity().is_some(), this.banner.empty_reads) {
                        this.banner.empty_reads += 1;
                        return;
                    }
                    this.accept_prompt(next, cx);
                }
                this.banner.loaded = true;
                cx.notify();
            })
            .ok();
        }))
    }

    fn accept_prompt(&mut self, next: SessionPrompt, cx: &mut Context<Self>) {
        let banner = &mut self.banner;
        let signature = format::prompt_signature(Some(&next));
        if signature.is_empty() && !format::prompt_signature(banner.prompt.as_ref()).is_empty() {
            banner.closed = true;
        }
        if !signature.is_empty() {
            banner.closed = false;
        }
        if let Some((_, answered_signature, at)) = &banner.answered {
            if (!signature.is_empty() && signature != *answered_signature) || at.elapsed() > ANSWER_GRACE {
                banner.answered = None;
            }
        }
        banner.closes_at = (next.closes_in > 0).then(|| Instant::now() + Duration::from_secs(next.closes_in as u64));
        let placeholder = if next.input && format::sign_in_link(&next.links).is_some() {
            "http://localhost:…/callback?code=…"
        } else if !next.input && next.options.is_empty() && !next.screen.is_empty() {
            "Type into the menu and press Enter…"
        } else {
            "Type your answer…"
        };
        banner.typed.update(cx, |input, cx| input.set_placeholder(placeholder, cx));
        banner.prompt = Some(next);
    }

    fn shown_question(&self) -> Option<serde_json::Value> {
        let prompt = self.banner.prompt.as_ref().filter(|p| !p.options.is_empty())?;
        Some(json!({
            "title": prompt.title,
            "question": prompt.question,
            "options": prompt.options.iter().map(|o| o.label.clone()).collect::<Vec<_>>(),
        }))
    }

    pub(super) fn press(&mut self, keys: Vec<String>, label: String, cx: &mut Context<Self>) {
        let expect = self.shown_question();
        let body = match expect {
            Some(expect) => json!({ "keys": keys, "expect": expect }),
            None => json!({ "keys": keys }),
        };
        self.answer_with(label, vec![("keys", body)], cx);
    }

    fn answer_with(&mut self, label: String, calls: Vec<(&'static str, serde_json::Value)>, cx: &mut Context<Self>) {
        if self.banner.sending || self.banner.answered.is_some() {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        self.banner.sending = true;
        self.banner.answered = Some((label, format::prompt_signature(self.banner.prompt.as_ref()), Instant::now()));
        cx.notify();
        let base = api::session_path(&self.sandbox_id, &self.session_id);
        let task = store.update(cx, |store, cx| {
            store.call(cx, move |c| {
                for (endpoint, body) in calls {
                    c.post_unit(&format!("{base}/{endpoint}"), body)?;
                }
                Ok(())
            })
        });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.banner.sending = false;
                match result {
                    Ok(()) => {
                        this.banner.typing = false;
                        this.banner.typed.update(cx, |input, cx| input.set_text("", cx));
                        if let Some(store) = this.store.clone() {
                            let sandbox_id = this.sandbox_id.clone();
                            store.update(cx, |store, cx| store.refresh_sessions(&sandbox_id, cx));
                        }
                    }
                    Err(error) => {
                        this.banner.answered = None;
                        if let Some(store) = this.store.clone() {
                            store.update(cx, |store, cx| store.fail("Could not send your answer", error, cx));
                        }
                    }
                }
                this.load_prompt(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub(super) fn send_keys(&mut self, keys: Vec<String>, cx: &mut Context<Self>) {
        if self.banner.sending {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        self.banner.sending = true;
        cx.notify();
        let path = format!("{}/keys", api::session_path(&self.sandbox_id, &self.session_id));
        let task = store.update(cx, |store, cx| store.call(cx, move |c| c.post_unit(&path, json!({ "keys": keys }))));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            cx.background_executor().timer(Duration::from_millis(250)).await;
            this.update(cx, |this, cx| {
                this.banner.sending = false;
                if let Err(error) = result {
                    if let Some(store) = this.store.clone() {
                        store.update(cx, |store, cx| store.fail("Could not send the key", error, cx));
                    }
                }
                this.load_prompt(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn send_typed(&mut self, cx: &mut Context<Self>) {
        let text = self.banner.typed.read(cx).text().trim().to_string();
        if text.is_empty() {
            return;
        }
        let Some(prompt) = self.banner.prompt.clone() else { return };
        if prompt.input {
            let label = if format::sign_in_link(&prompt.links).is_some() { "Sent the sign-in address to Claude Code".to_string() } else { text.clone() };
            self.answer_with(label, vec![("input", json!({ "text": text }))], cx);
        } else if prompt.options.is_empty() {
            self.answer_with(text.clone(), vec![("input", json!({ "text": text }))], cx);
        } else {
            let calls = format::typed_answer_calls(&prompt, &text, self.shown_question());
            self.answer_with(text, calls, cx);
        }
    }

    fn start_typing(&mut self, window: &mut gpui::Window, cx: &mut Context<Self>) {
        self.banner.typing = true;
        let handle = self.banner.typed.read(cx).focus_handle(cx);
        handle.focus(window, cx);
        cx.notify();
    }

    pub(super) fn banner_options(&self) -> Vec<PromptOption> {
        self.banner.prompt.as_ref().map(|p| p.options.iter().filter(|o| !option_keys(o).is_empty()).cloned().collect()).unwrap_or_default()
    }

    pub(super) fn answer_banner_number(&mut self, number: usize, window: &mut gpui::Window, cx: &mut Context<Self>) -> bool {
        if !self.banner_wanted() || self.banner.answered.is_some() {
            return false;
        }
        let options = self.banner_options();
        if options.is_empty() {
            return false;
        }
        let digit = number.to_string();
        let Some(option) = options.iter().find(|o| o.key == digit).or_else(|| options.get(number - 1)).cloned() else { return false };
        if option.typed() {
            self.start_typing(window, cx);
        } else {
            self.press(option_keys(&option), option.label.clone(), cx);
        }
        true
    }

    pub(super) fn cancel_banner(&mut self, cx: &mut Context<Self>) -> bool {
        if !self.banner_wanted() || self.banner.answered.is_some() || self.banner.prompt.is_none() {
            return false;
        }
        self.press(vec!["Escape".into()], "Cancel".into(), cx);
        true
    }

    pub(super) fn render_banner(&mut self, cx: &mut Context<Self>) -> Option<AnyElement> {
        if !self.banner_wanted() {
            return None;
        }
        let theme = *cx.theme();
        if self.banner.answered.is_some() || self.banner.closed {
            let content: AnyElement = match &self.banner.answered {
                Some((label, _, _)) if label.starts_with("Sent ") => div().child(label.clone()).into_any_element(),
                Some((label, _, _)) => kit::line(vec![div().child("You chose").into_any_element(), kit::strong(label.clone(), &theme).into_any_element()]).into_any_element(),
                None => div().child("The dialog closed").into_any_element(),
            };
            let icon = if self.banner.answered.is_some() { "check" } else { "help" };
            return Some(settled(icon, content, &theme).into_any_element());
        }
        if !self.banner.loaded {
            if self.banner.loading_since.is_some_and(|since| since.elapsed() < SLOW_PROMPT) {
                return None;
            }
            return Some(settled("help", div().child("Reading what Claude is asking…").into_any_element(), &theme).into_any_element());
        }
        let activity = self.current_activity().filter(|a| format::card_kind(&a.tool).is_none()).cloned();
        let prompt = self.banner.prompt.clone().unwrap_or_default();
        let asks = activity.is_none() && !prompt.input && shows_as_question_card(&prompt);
        self.banner.typed.update(cx, |input, cx| input.set_placeholder(if asks { "Something else…" } else { "Type your answer…" }, cx));
        if asks {
            return Some(self.render_ask(&prompt, &theme, cx));
        }
        let mode = if activity.is_none() && prompt.input {
            Mode::Input
        } else if activity.is_none() && prompt.options.is_empty() && !prompt.screen.is_empty() {
            Mode::Screen
        } else {
            Mode::Options
        };
        Some(match mode {
            Mode::Input => self.render_input(&prompt, &theme, cx),
            Mode::Screen => self.render_screen(&prompt, &theme, cx),
            Mode::Options => self.render_options(&prompt, activity.as_ref(), &theme, cx),
        })
    }

    fn typed_form(&self, primary: bool, theme: &Theme, cx: &mut Context<Self>) -> gpui::Div {
        let empty = self.banner.typed.read(cx).text().trim().is_empty();
        let disabled = empty || self.banner.sending;
        div()
            .flex()
            .items_center()
            .gap_2()
            .child(kit::field(&self.banner.typed, false, false, theme).flex_1().min_w_0())
            .child(
                kit::pill_button("prompt-typed-send", primary.then_some("cornerDownLeft"), "Send", primary, theme)
                    .when(disabled, |d| d.opacity(0.45))
                    .on_click(cx.listener(|this, _, _, cx| this.send_typed(cx))),
            )
    }

    fn render_ask(&mut self, prompt: &SessionPrompt, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let options = self.banner_options();
        let typed_choice = options.iter().any(|option| option.typed());
        let header = question_header(prompt);
        let sending = self.banner.sending;
        let mut block = div().flex().flex_col().gap_1p5().child(
            div()
                .flex()
                .flex_wrap()
                .items_center()
                .gap_2()
                .when(!header.is_empty(), |d| {
                    d.child(
                        div()
                            .flex_none()
                            .px_1p5()
                            .py_0p5()
                            .rounded(px(5.))
                            .bg(theme.accent_soft)
                            .text_size(px(11.5))
                            .font_weight(FontWeight::MEDIUM)
                            .text_color(theme.link)
                            .child(header),
                    )
                })
                .child(div().text_size(px(13.5)).text_color(theme.text).child(prompt.question.clone())),
        );
        for (i, option) in question_choices(options).into_iter().enumerate() {
            let hover = theme.hover;
            let radio = div().flex_none().size(px(16.)).rounded_full().border_1().border_color(theme.border_strong);
            block = block.child(
                div()
                    .id(("prompt-ask-option", i))
                    .flex()
                    .items_center()
                    .gap_2p5()
                    .px_3()
                    .py_2()
                    .rounded(px(9.))
                    .border_1()
                    .border_color(theme.border)
                    .when(!sending, |d| d.cursor_pointer().hover(move |s| s.bg(hover)))
                    .child(radio)
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().text_size(px(13.)).text_color(theme.text).child(option.label.clone()))
                            .when(!option.detail.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(option.detail.clone()))),
                    )
                    .when(!option.key.is_empty(), |d| d.child(kit::key_cap(option.key.clone(), theme)))
                    .on_click(cx.listener(move |this, _, _, cx| this.press(option_keys(&option), option.label.clone(), cx))),
            );
        }
        let filled = !self.banner.typed.read(cx).text().trim().is_empty();
        if typed_choice {
            block = block.child(
                div()
                    .rounded(px(9.))
                    .border_1()
                    .border_color(if filled { theme.link } else { theme.border })
                    .when(filled, |d| d.bg(theme.accent_soft))
                    .px_3()
                    .py_1p5()
                    .text_size(px(13.))
                    .line_height(px(20.))
                    .text_color(theme.text)
                    .child(self.banner.typed.clone()),
            );
        }
        let footer = div()
            .flex()
            .items_center()
            .gap_2()
            .child(div().flex_1().min_w_0().text_size(px(12.)).text_color(theme.faint).child("Pick one, or type your own answer"))
            .child(
                kit::pill_button("prompt-ask-send", Some("cornerDownLeft"), "Send", true, theme)
                    .when(sending || !filled, |d| d.opacity(0.45))
                    .on_click(cx.listener(|this, _, _, cx| this.send_typed(cx))),
            );
        banner_card(theme)
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_size(px(13.5))
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(theme.text)
                    .child(kit::glyph("help", 15., theme.link))
                    .child("Claude needs your input"),
            )
            .child(block)
            .child(footer)
            .into_any_element()
    }

    fn render_input(&mut self, prompt: &SessionPrompt, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let sign_in = format::sign_in_link(&prompt.links);
        let others: Vec<String> = prompt.links.iter().filter(|l| Some(*l) != sign_in.as_ref()).cloned().collect();
        let title = [prompt.title.as_str(), prompt.question.as_str()].into_iter().find(|s| !s.trim().is_empty()).unwrap_or("Claude Code is asking for input").to_string();
        let mut text = div().flex_1().min_w_0().flex().flex_col().gap_1p5().child(title_text(title, theme));
        if let Some(link) = sign_in.clone() {
            text = text.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1p5()
                    .text_size(px(13.))
                    .text_color(theme.muted)
                    .child(div().flex().items_center().gap_2().child("1.").child(kit::pill_button("prompt-signin-open", Some("external"), "Open the sign-in page", true, theme).on_click(move |_, _, cx| cx.open_url(&link))))
                    .child(div().child("2. Sign in and approve. Your browser then lands on a page that cannot load, because it points at the sandbox’s localhost. That is expected."))
                    .child(div().child("3. Copy that page’s full address from the address bar and paste it here.")),
            );
        } else {
            let mut paragraphs = prompt.body.clone();
            if !prompt.title.is_empty() && !prompt.question.is_empty() {
                paragraphs.push(prompt.question.clone());
            }
            text = text.children(paragraphs.into_iter().map(|p| div().text_size(px(13.)).text_color(theme.muted).child(p)));
        }
        if !prompt.problem.is_empty() {
            text = text.child(kit::error_text(prompt.problem.clone(), theme));
        }
        for (i, link) in others.into_iter().enumerate() {
            let url = link.clone();
            text = text.child(
                div()
                    .id(("prompt-link", i))
                    .text_size(px(12.))
                    .text_color(theme.link)
                    .cursor_pointer()
                    .child(link)
                    .on_click(move |_, _, cx| cx.open_url(&url)),
            );
        }
        let sending = self.banner.sending;
        banner_card(theme)
            .child(div().flex().gap_2p5().child(kit::glyph(if sign_in.is_some() { "key" } else { "help" }, 15., theme.link)).child(text))
            .child(self.typed_form(true, theme, cx))
            .child(
                div().flex().gap_1p5().child(
                    kit::quick_key("prompt-input-esc", "Esc", sending, theme)
                        .on_click(cx.listener(|this, _, _, cx| this.press(vec!["Escape".into()], "Back".into(), cx))),
                ),
            )
            .into_any_element()
    }

    fn render_screen(&mut self, prompt: &SessionPrompt, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let sending = self.banner.sending;
        let keys: [(&str, &str, &str); 8] = [
            ("↑", "Up", "Up"),
            ("↓", "Down", "Down"),
            ("←", "Left", "Left"),
            ("→", "Right", "Right"),
            ("Enter", "Enter", "Enter"),
            ("Space", "Space", "Space, to toggle a checkbox"),
            ("Tab", "Tab", "Tab"),
            ("Esc", "Escape", "Escape, to go back or close"),
        ];
        let lines = prompt.screen.iter().map(|line| {
            let current = line.trim_start().starts_with('❯');
            div()
                .when(current, |d| d.text_color(theme.text).bg(theme.accent_soft))
                .child(if line.is_empty() { " ".to_string() } else { line.clone() })
        });
        banner_card(theme)
            .child(div().flex().items_center().gap_2p5().child(kit::glyph("terminal", 15., theme.link)).child(title_text("Claude Code is showing a menu".into(), theme)))
            .child(
                div()
                    .rounded(px(8.))
                    .bg(theme.code_bg)
                    .p_2()
                    .font_family(MONO_FONT)
                    .text_size(px(11.5))
                    .line_height(px(16.))
                    .text_color(theme.muted)
                    .flex()
                    .flex_col()
                    .children(lines),
            )
            .child(div().flex().flex_wrap().gap_1p5().children(keys.into_iter().map(|(label, key, title)| {
                let key = key.to_string();
                kit::quick_key(SharedString::from(format!("screen-key-{label}")), label, sending, theme)
                    .tooltip(kit::tip(title))
                    .on_click(cx.listener(move |this, _, _, cx| this.send_keys(vec![key.clone()], cx)))
            })))
            .child(self.typed_form(false, theme, cx))
            .into_any_element()
    }

    fn render_options(&mut self, prompt: &SessionPrompt, tool: Option<&SessionEvent>, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let options = self.banner_options();
        let detail = self.last_session.as_ref().map(|s| s.waiting_for.clone()).unwrap_or_default();
        let written = tool.map(|t| format::proposed_plan(t, &self.events)).unwrap_or_default();
        let plan = if written.is_empty() { prompt.plan.trim().to_string() } else { written };
        let plan_tool = tool.is_some_and(|t| t.tool == format::PLAN_TOOL) || !plan.is_empty();
        let tool = tool.filter(|_| !plan_tool);
        let command = tool.map(|t| crate::tool_format::tool_command(&t.input)).unwrap_or_default();
        let heading = match tool {
            None if plan_tool => "Approve Claude’s plan?".to_string(),
            Some(tool) => format!("Approve: {}?", crate::tool_format::tool_phrase(&tool.tool, &tool.input, crate::tool_format::Status::Running).to_lowercase()),
            None => [prompt.title.as_str(), prompt.question.as_str()].into_iter().find(|s| !s.trim().is_empty()).unwrap_or("Claude is waiting for you").to_string(),
        };
        let mut paragraphs = if tool.is_some() || !plan.is_empty() { Vec::new() } else { prompt.body.clone() };
        if tool.is_none() && !plan_tool && !prompt.title.is_empty() && !prompt.question.is_empty() {
            paragraphs.push(prompt.question.clone());
        }
        let sending = self.banner.sending;
        let mut text = div().flex_1().min_w_0().flex().flex_col().gap_1().child(title_text(heading, theme));
        if !plan.is_empty() {
            let mut blocks = div().flex().flex_col().gap_2().text_size(px(13.)).text_color(theme.text);
            for (block_ix, block) in crate::markdown::parse(&plan).iter().enumerate() {
                blocks = blocks.child(crate::transcript::render_block(310_000, block_ix, block, theme));
            }
            text = text.child(div().id("prompt-plan").max_h(px(360.)).overflow_y_scroll().mt_1().px_3().py_2().rounded(px(8.)).border_1().border_color(theme.border).bg(theme.code_bg).child(blocks));
        }
        if !command.is_empty() {
            text = text.child(
                div().id("prompt-command").max_h(px(150.)).overflow_y_scroll().rounded(px(6.)).bg(theme.code_bg).px_2().py_1().font_family(MONO_FONT).text_size(px(12.)).text_color(theme.text).child(command),
            );
        }
        text = text.children(paragraphs.into_iter().take(8).map(|p| div().text_size(px(13.)).text_color(theme.muted).child(p)));
        if options.is_empty() {
            let detail = if detail.is_empty() { "Input needed".to_string() } else { detail };
            text = text.child(div().text_size(px(12.)).text_color(theme.faint).child(format!("{detail}. Pick a key to answer it.")));
        }
        let mut card = banner_card(theme).child(div().flex().gap_2p5().child(kit::glyph("help", 15., theme.link)).child(text));
        if options.is_empty() {
            let fallback: [(&str, &str, &str); 3] = [("1", "1", "Choose option 1"), ("2", "2", "Choose option 2"), ("Enter", "Enter", "Confirm the highlighted choice")];
            card = card.child(
                div()
                    .flex()
                    .gap_1p5()
                    .children(fallback.into_iter().map(|(label, key, title)| {
                        let key = key.to_string();
                        kit::quick_key(SharedString::from(format!("fallback-{label}")), label, sending, theme)
                            .tooltip(kit::tip(title))
                            .on_click(cx.listener(move |this, _, _, cx| this.press(vec![key.clone()], label.to_string(), cx)))
                    }))
                    .child(
                        kit::quick_key("fallback-esc", "Esc", sending, theme)
                            .tooltip(kit::tip("Cancel"))
                            .on_click(cx.listener(|this, _, _, cx| this.press(vec!["Escape".into()], "Esc".into(), cx))),
                    ),
            );
            return card.into_any_element();
        }
        let typing = self.banner.typing;
        let mut list = div().flex().flex_col().gap_1();
        for (i, option) in options.into_iter().enumerate() {
            if option.typed() && typing {
                list = list.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .when(!option.key.is_empty(), |d| d.child(kit::key_cap(option.key.clone(), theme)))
                        .child(self.typed_form(true, theme, cx).flex_1()),
                );
                continue;
            }
            let current = option.label == "(current)";
            let label: SharedString = if current { "Now".into() } else { option.label.clone().into() };
            let detail = if current && option.detail.is_empty() { "Keep the conversation as it is".to_string() } else { option.detail.clone() };
            let hover = theme.hover;
            list = list.child(
                div()
                    .id(("prompt-option", i))
                    .flex()
                    .items_center()
                    .gap_2p5()
                    .px_3()
                    .py_2()
                    .rounded(px(9.))
                    .border_1()
                    .border_color(if option.selected { theme.link } else { theme.border })
                    .when(option.selected, |d| d.bg(theme.accent_soft))
                    .when(!sending, |d| d.cursor_pointer().hover(move |s| s.bg(hover)))
                    .child(if option.key.is_empty() { div().size(px(18.)).into_any_element() } else { kit::key_cap(option.key.clone(), theme).into_any_element() })
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().text_size(px(13.)).text_color(theme.text).child(label))
                            .when(!detail.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(detail))),
                    )
                    .on_click(cx.listener(move |this, _, window, cx| {
                        if option.typed() {
                            this.start_typing(window, cx);
                        } else {
                            this.press(option_keys(&option), option.label.clone(), cx);
                        }
                    })),
            );
        }
        let hover = theme.hover;
        list = list.child(
            div()
                .id("prompt-cancel")
                .flex()
                .items_center()
                .gap_2p5()
                .px_3()
                .py_1p5()
                .rounded(px(9.))
                .when(!sending, |d| d.cursor_pointer().hover(move |s| s.bg(hover)))
                .child(kit::key_cap("Esc", theme))
                .child(div().text_size(px(13.)).text_color(theme.muted).child("Cancel"))
                .on_click(cx.listener(|this, _, _, cx| this.press(vec!["Escape".into()], "Cancel".into(), cx))),
        );
        let seconds = self.banner.closes_at.map(|at| at.saturating_duration_since(Instant::now()).as_secs_f32().ceil() as u64).unwrap_or(0);
        if seconds > 0 {
            list = list.child(div().text_size(px(12.)).text_color(theme.faint).child(format!("Closes on its own in {seconds}s")));
        }
        card.child(list).into_any_element()
    }
}

fn title_text(text: String, theme: &Theme) -> gpui::Div {
    div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(text)
}

fn banner_card(theme: &Theme) -> gpui::Div {
    kit::card(theme).border_color(theme.link.opacity(0.45))
}

fn settled(icon: &str, content: AnyElement, theme: &Theme) -> gpui::Div {
    div()
        .w_full()
        .flex()
        .items_center()
        .gap_2()
        .px_3()
        .py_2p5()
        .rounded(px(12.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .text_size(px(13.))
        .text_color(theme.muted)
        .child(kit::glyph(icon, 15., if icon == "check" { theme.success } else { theme.link }))
        .child(div().flex_1().min_w_0().child(content))
        .child(div().text_size(px(12.)).text_color(theme.faint).child("…"))
}

impl SessionView {
    pub(super) fn on_card_key(&mut self, event: &gpui::KeyDownEvent, window: &mut gpui::Window, cx: &mut Context<Self>) {
        let keystroke = &event.keystroke;
        let modifiers = keystroke.modifiers;
        if modifiers.control || modifiers.alt || modifiers.platform || modifiers.function {
            return;
        }
        let key = keystroke.key.as_str();
        if key == "escape" && self.close_overlay(cx) {
            cx.stop_propagation();
            return;
        }
        if self.header.overlay.is_some() {
            return;
        }
        let root = self.focus_handle.is_focused(window);
        let composer_empty = self.composer.read(cx).focus_handle(cx).is_focused(window) && self.composer.read(cx).text().is_empty();
        if !root && !composer_empty {
            return;
        }
        if let Some(number) = key.parse::<usize>().ok().filter(|n| (1..=9).contains(n)).filter(|_| !modifiers.shift) {
            if self.answer_by_number(number, cx) || self.answer_banner_number(number, window, cx) {
                cx.stop_propagation();
            }
            return;
        }
        if root && key == "escape" && self.cancel_banner(cx) {
            cx.stop_propagation();
            return;
        }
        if root && key == "/" {
            self.focus_composer(window, cx);
            cx.stop_propagation();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::{question_choices, question_header, rereads_an_empty_prompt, shows_as_question_card};
    use crate::api::{PromptOption, SessionPrompt};

    #[test]
    fn shows_a_question_on_the_terminal_as_the_question_card() {
        let option = |key: &str, label: &str| PromptOption { key: key.into(), label: label.into(), ..Default::default() };
        let cancel = PromptOption { label: "Cancel".into(), keys: Some(vec!["Escape".into()]), ..Default::default() };
        let ask = SessionPrompt {
            title: "Ask · Database".into(),
            question: "Which database?".into(),
            options: vec![option("1", "Postgres"), option("2", "SQLite"), option("3", "Type something."), cancel],
            ..Default::default()
        };
        assert!(shows_as_question_card(&ask));
        assert_eq!(question_header(&ask), "Database");
        assert_eq!(question_choices(ask.options.clone()).iter().map(|o| o.label.as_str()).collect::<Vec<_>>(), ["Postgres", "SQLite"]);
        let many = SessionPrompt { options: vec![option("1", "[ ] Lint"), option("2", "[ ] Test")], ..ask.clone() };
        assert!(!shows_as_question_card(&many));
        let bash = SessionPrompt { title: "Bash command".into(), ..ask.clone() };
        assert!(!shows_as_question_card(&bash));
        assert_eq!(question_header(&bash), "");
    }

    #[test]
    fn reads_claudes_dialog_again_a_few_times_before_showing_a_generic_card() {
        assert!(rereads_an_empty_prompt(true, true, false, 0));
        assert!(rereads_an_empty_prompt(true, true, false, 3));
        assert!(!rereads_an_empty_prompt(true, true, false, 4));
        assert!(!rereads_an_empty_prompt(false, true, false, 0));
        assert!(!rereads_an_empty_prompt(true, false, false, 0));
        assert!(!rereads_an_empty_prompt(true, true, true, 0));
    }
}
