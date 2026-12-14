use gpui::{
    App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString,
    Subscription, Window, actions, div, prelude::*, px,
};

use crate::api::Size;
use crate::input::{InputEvent, TextInput};
use crate::theme::ActiveTheme;
use crate::ui::button;

actions!(dialog, [NextChoice, PreviousChoice]);

pub fn bind_keys(cx: &mut App) {
    cx.bind_keys([
        crate::ui::bind("tab", NextChoice, Some("Dialog")),
        crate::ui::bind("shift-tab", PreviousChoice, Some("Dialog")),
    ]);
}

pub enum DialogEvent {
    NewSession { sandbox_id: String, prompt: String },
    NewSandbox { name: String, size: String },
    Rename { sandbox_id: String, name: String },
    Dismiss,
}

#[derive(Clone)]
pub struct Choice {
    pub id: String,
    pub label: SharedString,
    pub detail: SharedString,
}

pub enum Kind {
    NewSession,
    NewSandbox,
    Rename { sandbox_id: String },
}

pub struct Dialog {
    kind: Kind,
    input: Entity<TextInput>,
    choices: Vec<Choice>,
    selected: usize,
    note: Option<SharedString>,
    _subscription: Subscription,
}

impl EventEmitter<DialogEvent> for Dialog {}

impl Dialog {
    fn build(kind: Kind, input: Entity<TextInput>, choices: Vec<Choice>, selected: usize, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let subscription = cx.subscribe_in(&input, window, |this: &mut Self, _, event, _, cx| match event {
            InputEvent::Submit => this.confirm(cx),
            InputEvent::Cancel => cx.emit(DialogEvent::Dismiss),
            _ => {}
        });
        input.read(cx).focus_handle(cx).focus(window, cx);
        Self { kind, input, choices, selected, note: None, _subscription: subscription }
    }

    pub fn new_session(choices: Vec<Choice>, selected: usize, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, "What should Claude do?").multiline(10));
        let mut dialog = Self::build(Kind::NewSession, input, choices, selected, window, cx);
        if dialog.choices.is_empty() {
            dialog.note = Some("No sandbox is running. Start one first, then start a session in it.".into());
        }
        dialog
    }

    pub fn new_sandbox(sizes: &[Size], window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, "Name (optional, a random name otherwise)"));
        let choices: Vec<Choice> = sizes
            .iter()
            .map(|s| Choice {
                id: s.name.clone(),
                label: s.name.clone().into(),
                detail: format!("{} CPU · {} GB · {} GB disk", s.cpus, s.memory_mb / 1024, s.disk_gb).into(),
            })
            .collect();
        let selected = choices.iter().position(|c| c.id == "medium").unwrap_or(0);
        Self::build(Kind::NewSandbox, input, choices, selected, window, cx)
    }

    pub fn rename(sandbox_id: String, current: &str, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let current = current.to_string();
        let input = cx.new(|cx| {
            let mut input = TextInput::new(cx, "New name");
            input.set_text(current, cx);
            input.select_all_text(cx);
            input
        });
        Self::build(Kind::Rename { sandbox_id }, input, Vec::new(), 0, window, cx)
    }

    fn confirm(&mut self, cx: &mut Context<Self>) {
        let text = self.input.read(cx).text().trim().to_string();
        let choice = self.choices.get(self.selected).map(|c| c.id.clone());
        match &self.kind {
            Kind::NewSession => {
                let Some(sandbox_id) = choice else { return };
                if text.is_empty() {
                    self.note = Some("Write what Claude should do first.".into());
                    cx.notify();
                    return;
                }
                cx.emit(DialogEvent::NewSession { sandbox_id, prompt: text });
            }
            Kind::NewSandbox => cx.emit(DialogEvent::NewSandbox { name: text, size: choice.unwrap_or_default() }),
            Kind::Rename { sandbox_id } => {
                if text.is_empty() {
                    return;
                }
                cx.emit(DialogEvent::Rename { sandbox_id: sandbox_id.clone(), name: text });
            }
        }
    }

    fn cycle(&mut self, delta: isize, cx: &mut Context<Self>) {
        if self.choices.is_empty() {
            return;
        }
        let len = self.choices.len() as isize;
        self.selected = ((self.selected as isize + delta).rem_euclid(len)) as usize;
        cx.notify();
    }
}

impl Focusable for Dialog {
    fn focus_handle(&self, cx: &App) -> FocusHandle {
        self.input.read(cx).focus_handle(cx)
    }
}

impl Render for Dialog {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let (title, subtitle, action, choice_label) = match &self.kind {
            Kind::NewSession => ("New Claude session", "Claude starts in the sandbox you pick and works on your prompt.", "Start Session", "Sandbox"),
            Kind::NewSandbox => ("New sandbox", "A fresh Linux computer with Claude Code, Chrome and your GitHub access.", "Create Sandbox", "Size"),
            Kind::Rename { .. } => ("Rename sandbox", "", "Rename", ""),
        };
        let multiline = matches!(self.kind, Kind::NewSession);
        let choices = div()
            .flex()
            .flex_col()
            .gap_1p5()
            .child(
                div()
                    .flex()
                    .items_center()
                    .child(div().flex_1().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(choice_label))
                    .child(div().text_size(px(11.5)).text_color(theme.faint).child("Tab to switch")),
            )
            .child(div().flex().flex_wrap().gap_1p5().children(self.choices.iter().enumerate().map(|(i, choice)| {
                let selected = i == self.selected;
                div()
                    .id(("choice", i))
                    .px_3()
                    .py_1p5()
                    .rounded(px(8.))
                    .bg(if selected { theme.accent } else { theme.field })
                    .cursor_pointer()
                    .when(!selected, |d| d.hover(|s| s.bg(theme.selected)))
                    .flex()
                    .flex_col()
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.selected = i;
                        cx.notify();
                    }))
                    .child(div().text_size(px(13.)).font_weight(FontWeight::MEDIUM).text_color(if selected { theme.accent_text } else { theme.text }).child(choice.label.clone()))
                    .when(!choice.detail.is_empty(), |d| {
                        d.child(div().text_size(px(11.)).text_color(if selected { theme.accent_text.opacity(0.8) } else { theme.faint }).child(choice.detail.clone()))
                    })
            })));
        let field = div()
            .rounded(px(8.))
            .border_1()
            .border_color(theme.focus_ring)
            .bg(theme.app)
            .px_3()
            .py_2()
            .when(multiline, |d| d.min_h(px(96.)))
            .text_size(px(14.))
            .line_height(px(20.))
            .text_color(theme.text)
            .child(self.input.clone());
        let has_choices = !self.choices.is_empty();
        let mut parts: Vec<gpui::AnyElement> = Vec::new();
        if multiline {
            parts.push(field.into_any_element());
            if has_choices {
                parts.push(choices.into_any_element());
            }
        } else {
            if has_choices {
                parts.push(choices.into_any_element());
            }
            parts.push(field.into_any_element());
        }
        div()
            .key_context("Dialog")
            .on_action(cx.listener(|this, _: &NextChoice, _, cx| this.cycle(1, cx)))
            .on_action(cx.listener(|this, _: &PreviousChoice, _, cx| this.cycle(-1, cx)))
            .w(px(540.))
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border_strong)
            .bg(theme.elevated)
            .shadow_2xl()
            .p_5()
            .flex()
            .flex_col()
            .gap_4()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(div().text_size(px(15.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(title))
                    .when(!subtitle.is_empty(), |d| d.child(div().text_size(px(12.5)).text_color(theme.muted).child(subtitle))),
            )
            .children(parts)
            .when_some(self.note.clone(), |d, note| d.child(div().text_size(px(12.5)).text_color(theme.warning).child(note)))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .pt_1()
                    .child(div().text_size(px(11.5)).text_color(theme.faint).child(if multiline { "Shift-Return for a new line" } else { "" }))
                    .child(div().flex_1())
                    .child(button("dialog-cancel", "Cancel").on_click(cx.listener(|_, _, _, cx| cx.emit(DialogEvent::Dismiss))))
                    .child(
                        button("dialog-confirm", action)
                            .primary()
                            .disabled(matches!(self.kind, Kind::NewSession) && self.choices.is_empty())
                            .on_click(cx.listener(|this, _, _, cx| this.confirm(cx))),
                    ),
            )
    }
}
