use std::time::Duration;

use gpui::{AnyElement, Context, Entity, FontWeight, SharedString, Subscription, Task, div, prelude::*, px};

use super::SessionView;
use super::format::{self, Answer, CardKind, MAX_QUESTION_OPTIONS, Question, Step};
use super::kit;
use crate::api::{self, SessionEvent};
use crate::input::{InputEvent, TextInput};
use crate::theme::{ActiveTheme, Theme};

pub struct QuestionState {
    for_id: String,
    questions: Vec<Question>,
    answers: Vec<Answer>,
    others: Vec<Option<Entity<TextInput>>>,
    pub(super) submitting: bool,
    stalled: bool,
    _retry: Option<Task<()>>,
    _subscriptions: Vec<Subscription>,
}

impl QuestionState {
    pub fn new() -> Self {
        Self { for_id: String::new(), questions: Vec::new(), answers: Vec::new(), others: Vec::new(), submitting: false, stalled: false, _retry: None, _subscriptions: Vec::new() }
    }

    fn lone(&self) -> bool {
        self.questions.len() == 1 && !self.questions[0].multi_select
    }
}

impl SessionView {
    pub(super) fn current_activity(&self) -> Option<&SessionEvent> {
        let mut answered: std::collections::HashSet<&str> = std::collections::HashSet::new();
        for event in self.events.iter().rev() {
            match event.kind.as_str() {
                "tool_result" => {
                    answered.insert(event.tool_use_id.as_str());
                }
                "tool_use" if !event.tool_use_id.is_empty() && !answered.contains(event.tool_use_id.as_str()) => return Some(event),
                "user" | "assistant" if !(event.kind == "assistant" && event.text.trim().is_empty()) => return None,
                "notice" if event.text == "Interrupted" => return None,
                _ => {}
            }
        }
        None
    }

    pub(super) fn busy(&self) -> bool {
        self.last_session.as_ref().is_some_and(|s| s.running && (s.working || s.waiting || !s.sign_in.is_empty()))
    }

    pub(super) fn pending_question(&self) -> Option<SessionEvent> {
        if !self.busy() {
            return None;
        }
        let event = self.current_activity()?;
        (format::card_kind(&event.tool) == Some(CardKind::Question) && !format::parse_questions(&event.input).is_empty()).then(|| event.clone())
    }

    pub(super) fn sync_question(&mut self, cx: &mut Context<Self>) {
        let Some(event) = self.pending_question() else {
            if !self.question.for_id.is_empty() && !self.question.submitting {
                self.question = QuestionState::new();
            }
            return;
        };
        let id = if event.tool_use_id.is_empty() { event.id.clone() } else { event.tool_use_id.clone() };
        if self.question.for_id == id {
            return;
        }
        let questions = format::parse_questions(&event.input);
        let mut state = QuestionState::new();
        state.for_id = id;
        state.answers = questions.iter().map(|_| Answer::default()).collect();
        for (index, question) in questions.iter().enumerate() {
            if question.multi_select {
                state.others.push(None);
                continue;
            }
            let input = cx.new(|cx| TextInput::new(cx, "Something else…"));
            state._subscriptions.push(cx.subscribe(&input, move |this: &mut SessionView, input, event: &InputEvent, cx| match event {
                InputEvent::Changed => {
                    let text = input.read(cx).text().to_string();
                    if let Some(answer) = this.question.answers.get_mut(index) {
                        answer.other = text.clone();
                        if !text.trim().is_empty() {
                            answer.selected.clear();
                        }
                    }
                    cx.notify();
                }
                InputEvent::Submit => {
                    let filled = this.question.answers.get(index).is_some_and(|a| !a.other.trim().is_empty());
                    if this.question.lone() && filled {
                        this.submit_answers(cx);
                    }
                }
                _ => {}
            }));
            state.others.push(Some(input));
        }
        state.questions = questions;
        self.question = state;
        cx.notify();
    }

    pub(super) fn has_open_question(&self) -> bool {
        !self.question.for_id.is_empty() && !self.question.submitting
    }

    pub(super) fn choose_option(&mut self, question_index: usize, option_index: usize, cx: &mut Context<Self>) {
        if self.question.submitting {
            return;
        }
        let Some(question) = self.question.questions.get(question_index).cloned() else { return };
        if option_index >= question.options.len().min(MAX_QUESTION_OPTIONS) {
            return;
        }
        let Some(answer) = self.question.answers.get_mut(question_index) else { return };
        if question.multi_select {
            if let Some(at) = answer.selected.iter().position(|o| *o == option_index) {
                answer.selected.remove(at);
            } else {
                answer.selected.push(option_index);
            }
        } else {
            answer.selected = vec![option_index];
            answer.other.clear();
            if let Some(Some(input)) = self.question.others.get(question_index).cloned() {
                input.update(cx, |input, cx| input.set_text("", cx));
                if let Some(answer) = self.question.answers.get_mut(question_index) {
                    answer.selected = vec![option_index];
                }
            }
        }
        cx.notify();
        if self.question.lone() {
            self.submit_answers(cx);
        }
    }

    pub(super) fn answer_by_number(&mut self, number: usize, cx: &mut Context<Self>) -> bool {
        if !self.has_open_question() {
            return false;
        }
        let target = self
            .question
            .questions
            .iter()
            .enumerate()
            .find(|(i, q)| !format::answer_complete(q, self.question.answers.get(*i)) || q.multi_select)
            .map(|(i, _)| i)
            .unwrap_or(0);
        self.choose_option(target, number - 1, cx);
        true
    }

    pub(super) fn submit_answers(&mut self, cx: &mut Context<Self>) {
        if self.question.submitting {
            return;
        }
        let ready = self.question.questions.iter().enumerate().all(|(i, q)| format::answer_complete(q, self.question.answers.get(i)));
        if !ready {
            return;
        }
        let Some(client) = self.client.clone() else { return };
        let steps = format::answer_plan(&self.question.questions, &self.question.answers);
        self.question.submitting = true;
        self.question.stalled = false;
        cx.notify();
        let base = api::session_path(&self.sandbox_id, &self.session_id);
        let task = cx.background_executor().spawn(async move {
            for step in steps {
                match step {
                    Step::Keys(keys) => client.post_unit(&format!("{base}/keys"), serde_json::json!({ "keys": keys }))?,
                    Step::Text(text) => client.post_unit(&format!("{base}/input"), serde_json::json!({ "text": text }))?,
                }
            }
            Ok::<(), api::ApiError>(())
        });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| match result {
                Ok(()) => {
                    this.refocus_composer_once_answered(cx);
                    this.question._retry = Some(cx.spawn(async move |this, cx| {
                        cx.background_executor().timer(Duration::from_secs(8)).await;
                        this.update(cx, |this, cx| {
                            if this.question.submitting {
                                this.question.submitting = false;
                                this.question.stalled = true;
                                cx.notify();
                            }
                        })
                        .ok();
                    }));
                }
                Err(error) => {
                    this.question.submitting = false;
                    if let Some(store) = this.store.clone() {
                        store.update(cx, |store, cx| store.fail("Could not send your answer", error, cx));
                    }
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
    }

    pub(super) fn render_question(&mut self, index: usize, event: &SessionEvent, result: Option<&SessionEvent>, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let id = if event.tool_use_id.is_empty() { &event.id } else { &event.tool_use_id };
        let questions = format::parse_questions(&event.input);
        let pending = result.is_none() && self.question.for_id == *id;
        if pending && self.question.submitting {
            let pairs = format::answer_summary(&self.question.questions, &self.question.answers);
            return answered(&theme, "Sending your answer…", "clock", theme.faint, pairs, None).into_any_element();
        }
        if pending {
            return self.question_card(index, &theme, cx);
        }
        match result {
            Some(result) if !result.is_error => {
                let pairs = format::parse_answers(&result.text);
                let raw = pairs.is_empty().then(|| result.text.clone());
                answered(&theme, "You answered", "check", theme.success, pairs, raw).into_any_element()
            }
            _ => {
                let label = if result.is_some_and(|r| r.is_error) { "Question dismissed" } else { "Question went unanswered" };
                let joined = questions.iter().map(|q| q.question.clone()).collect::<Vec<_>>().join(" · ");
                kit::done_row(
                    "help",
                    theme.faint,
                    true,
                    div().flex().flex_col().child(label).when(!joined.is_empty(), |d| d.child(kit::detail(joined, &theme))),
                    &theme,
                )
                .into_any_element()
            }
        }
    }

    fn question_card(&mut self, index: usize, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let state = &self.question;
        let lone = state.lone();
        let ready = state.questions.iter().enumerate().all(|(i, q)| format::answer_complete(q, state.answers.get(i)));
        let mut card = kit::card(theme).child(
            div()
                .flex()
                .items_center()
                .gap_2()
                .text_size(px(13.5))
                .font_weight(FontWeight::SEMIBOLD)
                .text_color(theme.text)
                .child(kit::glyph("help", 15., theme.link))
                .child("Claude needs your input"),
        );
        for (qi, question) in state.questions.iter().enumerate() {
            let answer = state.answers.get(qi).cloned().unwrap_or_default();
            let mut block = div()
                .flex()
                .flex_col()
                .gap_1p5()
                .child(
                    div()
                        .flex()
                        .flex_wrap()
                        .items_center()
                        .gap_2()
                        .when(!question.header.is_empty(), |d| {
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
                                    .child(question.header.clone()),
                            )
                        })
                        .child(div().text_size(px(13.5)).text_color(theme.text).child(question.question.clone())),
                )
                .when(question.multi_select, |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child("Select all that apply")));
            for (oi, option) in question.options.iter().take(MAX_QUESTION_OPTIONS).enumerate() {
                let selected = answer.selected.contains(&oi);
                let (hover, border) = (theme.hover, if selected { theme.link } else { theme.border });
                let mark = div()
                    .flex_none()
                    .size(px(16.))
                    .flex()
                    .items_center()
                    .justify_center()
                    .border_1()
                    .border_color(if selected { theme.link } else { theme.border_strong })
                    .when(question.multi_select, |d| d.rounded(px(4.)))
                    .when(!question.multi_select, |d| d.rounded_full())
                    .when(selected, |d| d.bg(theme.link).child(kit::glyph("check", 11., theme.accent_text)));
                block = block.child(
                    div()
                        .id(SharedString::from(format!("ask-{index}-{qi}-{oi}")))
                        .flex()
                        .items_center()
                        .gap_2p5()
                        .px_3()
                        .py_2()
                        .rounded(px(9.))
                        .border_1()
                        .border_color(border)
                        .when(selected, |d| d.bg(theme.accent_soft))
                        .cursor_pointer()
                        .hover(move |s| s.bg(hover))
                        .child(mark)
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .flex_col()
                                .child(div().text_size(px(13.)).text_color(theme.text).child(option.label.clone()))
                                .when(!option.description.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(option.description.clone()))),
                        )
                        .child(kit::key_cap((oi + 1).to_string(), theme))
                        .on_click(cx.listener(move |this, _, _, cx| this.choose_option(qi, oi, cx))),
                );
            }
            if let Some(Some(input)) = state.others.get(qi) {
                let filled = !answer.other.trim().is_empty();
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
                        .child(input.clone()),
                );
            }
            card = card.child(block);
        }
        if !lone || state.questions.first().is_some_and(|q| !q.options.is_empty()) {
            let footnote = if state.stalled {
                "No reply yet. Try again, or use the terminal."
            } else if lone {
                "Pick one, or type your own answer"
            } else {
                "Answer each question, then send"
            };
            let label = if lone { "Send" } else { "Send answers" };
            card = card.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0().text_size(px(12.)).text_color(if state.stalled { theme.warning } else { theme.faint }).child(footnote))
                    .child(
                        kit::pill_button(SharedString::from(format!("ask-send-{index}")), Some("cornerDownLeft"), label, true, theme)
                            .when(!ready, |d| d.opacity(0.45))
                            .on_click(cx.listener(|this, _, _, cx| this.submit_answers(cx))),
                    ),
            );
        }
        card.into_any_element()
    }
}

fn answered(theme: &Theme, title: &str, icon: &str, color: gpui::Hsla, pairs: Vec<(String, String)>, raw: Option<String>) -> gpui::Div {
    let title = title.to_string();
    let theme = *theme;
    kit::done_row(
        icon,
        color,
        false,
        div()
            .flex()
            .flex_col()
            .gap_1()
            .child(div().font_weight(FontWeight::MEDIUM).child(title))
            .children(pairs.into_iter().map(move |(question, answer)| {
                div()
                    .flex()
                    .flex_col()
                    .child(div().text_size(px(12.)).text_color(theme.muted).child(question))
                    .child(div().text_size(px(13.)).text_color(theme.text).child(answer))
            }))
            .when_some(raw, |d, raw| d.child(kit::detail(raw, &theme))),
        &theme,
    )
}
