use gpui::{
    App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString,
    Subscription, Window, actions, div, prelude::*, px,
};

use crate::api::Size;
use crate::input::{InputEvent, TextInput};
use crate::theme::ActiveTheme;
use crate::ui::button;

actions!(dialog, [NextChoice, PreviousChoice, NextModel, NextSubagentModel]);

pub fn bind_keys(cx: &mut App) {
    cx.bind_keys([
        crate::ui::bind("tab", NextChoice, Some("Dialog")),
        crate::ui::bind("shift-tab", PreviousChoice, Some("Dialog")),
        crate::ui::bind("alt-m", NextModel, Some("Dialog")),
        crate::ui::bind("alt-g", NextSubagentModel, Some("Dialog")),
    ]);
}

pub enum DialogEvent {
    NewSession { target: String, prompt: String, model: String, subagent_model: String },
    NewSandbox { name: String, size: String },
    Rename { sandbox_id: String, name: String },
    Fork { sandbox_id: String, name: String },
    Delete { sandbox_id: String },
    Power { sandbox_id: String, restart: bool },
    FromTemplate { template: String, name: String },
    EnvVar { key: String, value: String },
    Confirmed,
    Dismiss,
}

pub struct ModelPick {
    pub models: Vec<(String, String)>,
    pub model: usize,
    pub subagents: Vec<(String, String)>,
    pub subagent: usize,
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
    Fork { sandbox_id: String, name: String, running: bool },
    Delete { sandbox_id: String, name: String, offline_worker: Option<String> },
    Power { sandbox_id: String, name: String, restart: bool },
    FromTemplate { template: String },
    EnvVar,
    Confirm { title: String, detail: String, label: String, danger: bool },
}

impl Kind {
    fn confirm_only(&self) -> bool {
        matches!(self, Kind::Power { .. } | Kind::Confirm { .. } | Kind::Delete { .. })
    }
}

pub struct Dialog {
    kind: Kind,
    input: Entity<TextInput>,
    choices: Vec<Choice>,
    selected: usize,
    note: Option<SharedString>,
    hint: Option<SharedString>,
    confirm_focus: FocusHandle,
    models: Vec<(String, String)>,
    model: usize,
    subagents: Vec<(String, String)>,
    subagent: usize,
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
        let confirm_focus = cx.focus_handle();
        if kind.confirm_only() {
            confirm_focus.focus(window, cx);
        } else {
            input.read(cx).focus_handle(cx).focus(window, cx);
        }
        Self { kind, input, choices, selected, note: None, hint: None, confirm_focus, models: Vec::new(), model: 0, subagents: Vec::new(), subagent: 0, _subscription: subscription }
    }

    pub fn new_session(choices: Vec<Choice>, selected: usize, models: ModelPick, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, "What should Claude do?").multiline(10));
        let mut dialog = Self::build(Kind::NewSession, input, choices, selected, window, cx);
        dialog.models = models.models;
        dialog.model = models.model;
        dialog.subagents = models.subagents;
        dialog.subagent = models.subagent;
        if dialog.choices.is_empty() {
            dialog.note = Some("None of your sandboxes can take a session right now. Open Sandboxes to see why.".into());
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
                detail: s.summary().into(),
            })
            .collect();
        let wanted = sizes.iter().find(|s| s.default).map(|s| s.name.as_str()).unwrap_or("medium");
        let selected = choices.iter().position(|c| c.id == wanted).unwrap_or(0);
        Self::build(Kind::NewSandbox, input, choices, selected, window, cx)
    }

    pub fn retry_new_sandbox(sizes: &[Size], name: &str, size: &str, error: &crate::api::ApiError, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let mut dialog = Self::new_sandbox(sizes, window, cx);
        let name = name.to_string();
        dialog.input.update(cx, |input, cx| input.set_text(name, cx));
        let fitting = error.fits.as_ref().and_then(|fits| {
            sizes
                .iter()
                .filter(|s| s.cpus <= fits.cpus && s.memory_mb <= fits.memory_mb && s.disk_gb <= fits.disk_gb)
                .max_by_key(|s| (s.memory_mb, s.cpus, s.disk_gb))
        });
        let wanted = fitting.map(|s| s.name.as_str()).unwrap_or(size);
        if let Some(i) = dialog.choices.iter().position(|c| c.id == wanted) {
            dialog.selected = i;
        }
        let mut note = error.message.clone();
        if let Some(fit) = fitting.filter(|f| f.name != size) {
            note.push_str(&format!(" {} is picked now, the largest size that fits.", fit.name));
        }
        dialog.note = Some(note.into());
        dialog
    }

    pub fn power(sandbox_id: String, name: String, restart: bool, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, ""));
        Self::build(Kind::Power { sandbox_id, name, restart }, input, Vec::new(), 0, window, cx)
    }

    pub fn confirm_action(title: String, detail: String, label: String, danger: bool, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, ""));
        Self::build(Kind::Confirm { title, detail, label, danger }, input, Vec::new(), 0, window, cx)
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

    pub fn fork(sandbox_id: String, name: String, running: bool, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let placeholder = format!("{name}-fork");
        let input = cx.new(|cx| TextInput::new(cx, placeholder));
        let mut dialog = Self::build(Kind::Fork { sandbox_id, name, running }, input, Vec::new(), 0, window, cx);
        dialog.hint = Some("Optional. Lowercase letters, digits and dashes, up to 40 characters.".into());
        dialog
    }

    pub fn delete(sandbox_id: String, name: String, offline_worker: Option<String>, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, ""));
        Self::build(Kind::Delete { sandbox_id, name, offline_worker }, input, Vec::new(), 0, window, cx)
    }

    pub fn single(kind: Kind, placeholder: &str, initial: &str, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let placeholder = placeholder.to_string();
        let initial = initial.to_string();
        let input = cx.new(|cx| {
            let mut input = TextInput::new(cx, placeholder);
            if !initial.is_empty() {
                input.set_text(initial, cx);
                input.select_all_text(cx);
            }
            input
        });
        Self::build(kind, input, Vec::new(), 0, window, cx)
    }

    fn warn(&mut self, note: &str, cx: &mut Context<Self>) {
        self.note = Some(note.to_string().into());
        cx.notify();
    }

    fn confirm(&mut self, cx: &mut Context<Self>) {
        let text = self.input.read(cx).text().trim().to_string();
        let choice = self.choices.get(self.selected).map(|c| c.id.clone());
        match &self.kind {
            Kind::NewSession => {
                let Some(target) = choice else { return };
                if text.is_empty() {
                    self.note = Some("Write what Claude should do first.".into());
                    cx.notify();
                    return;
                }
                let model = self.models.get(self.model).map(|m| m.0.clone()).unwrap_or_default();
                let subagent_model = self.subagents.get(self.subagent).map(|m| m.0.clone()).unwrap_or_default();
                cx.emit(DialogEvent::NewSession { target, prompt: text, model, subagent_model });
            }
            Kind::NewSandbox => cx.emit(DialogEvent::NewSandbox { name: text, size: choice.unwrap_or_default() }),
            Kind::Rename { sandbox_id } => {
                if text.is_empty() {
                    return;
                }
                cx.emit(DialogEvent::Rename { sandbox_id: sandbox_id.clone(), name: text });
            }
            Kind::Fork { sandbox_id, .. } => {
                if !text.is_empty() && !valid_name(&text) {
                    return self.warn("Lowercase letters, digits and dashes, up to 40 characters, with at least one letter", cx);
                }
                cx.emit(DialogEvent::Fork { sandbox_id: sandbox_id.clone(), name: text })
            }
            Kind::Delete { sandbox_id, .. } => cx.emit(DialogEvent::Delete { sandbox_id: sandbox_id.clone() }),
            Kind::Power { sandbox_id, restart, .. } => cx.emit(DialogEvent::Power { sandbox_id: sandbox_id.clone(), restart: *restart }),
            Kind::FromTemplate { template } => cx.emit(DialogEvent::FromTemplate { template: template.clone(), name: text }),
            Kind::EnvVar => {
                let Some((key, value)) = text.split_once('=') else {
                    return self.warn("Write it as NAME=value.", cx);
                };
                let key = key.trim();
                if key.is_empty() || !key.chars().all(|c| c.is_ascii_alphanumeric() || c == '_') {
                    return self.warn("Names use letters, digits and underscores.", cx);
                }
                cx.emit(DialogEvent::EnvVar { key: key.to_string(), value: value.trim().to_string() });
            }
            Kind::Confirm { .. } => cx.emit(DialogEvent::Confirmed),
        }
    }

    fn cycle_model(&mut self, cx: &mut Context<Self>) {
        if !self.models.is_empty() {
            self.model = (self.model + 1) % self.models.len();
            cx.notify();
        }
    }

    fn cycle_subagent(&mut self, cx: &mut Context<Self>) {
        if !self.subagents.is_empty() {
            self.subagent = (self.subagent + 1) % self.subagents.len();
            cx.notify();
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
        if self.kind.confirm_only() {
            return self.confirm_focus.clone();
        }
        self.input.read(cx).focus_handle(cx)
    }
}

impl Render for Dialog {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let (title, subtitle, action, choice_label): (SharedString, SharedString, SharedString, &str) = match &self.kind {
            Kind::Confirm { title, detail, label, .. } => (title.clone().into(), detail.clone().into(), label.clone().into(), ""),
            Kind::Power { name, restart: true, .. } => {
                (format!("Restart {name}?").into(), "This reboots the sandbox and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept.".into(), "Restart sandbox".into(), "")
            }
            Kind::Power { name, restart: false, .. } => {
                (format!("Stop {name}?").into(), "This shuts down the sandbox and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept.".into(), "Stop sandbox".into(), "")
            }
            Kind::NewSession => ("New Claude session".into(), "Claude starts in the sandbox you pick and works on your prompt.".into(), "Start Session".into(), "Sandbox"),
            Kind::NewSandbox => ("New sandbox".into(), "A fresh Linux sandbox with Claude Code, Chrome and your GitHub access.".into(), "Create Sandbox".into(), "Size"),
            Kind::Rename { .. } => ("Rename sandbox".into(), "".into(), "Rename".into(), ""),
            Kind::Fork { name, running, .. } => (
                format!("Fork {name}").into(),
                if *running {
                    "Copies the disk into a new sandbox. Files, packages and Claude history carry over; running processes don't. Anything writing to this sandbox's disk waits until the copy is made, which takes a minute or more with several GB of data; stop it first to avoid that.".into()
                } else {
                    "Copies the disk into a new sandbox. Files, packages and Claude history carry over.".into()
                },
                "Fork sandbox".into(),
                "Name",
            ),
            Kind::Delete { name, offline_worker, .. } => (
                format!("Delete {name}?").into(),
                match offline_worker {
                    Some(worker) => format!("This permanently deletes the sandbox and its disk, including any uncommitted work. Pushed branches on GitHub are not affected. {worker} is offline, so the sandbox shows as deleting until it reconnects.").into(),
                    None => "This permanently deletes the sandbox and its disk, including any uncommitted work. Pushed branches on GitHub are not affected.".into(),
                },
                "Delete sandbox".into(),
                "",
            ),
            Kind::FromTemplate { .. } => ("New sandbox from template".into(), "Leave the name empty for a random one.".into(), "Create Sandbox".into(), ""),
            Kind::EnvVar => ("Environment variable".into(), "Every sandbox you own sees it within seconds, running ones included. Write NAME=value.".into(), "Save".into(), ""),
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
        let confirm_only = self.kind.confirm_only();
        let danger = matches!(self.kind, Kind::Confirm { danger: true, .. } | Kind::Delete { .. });
        let field_label = matches!(self.kind, Kind::Fork { .. }).then_some(choice_label);
        let mut parts: Vec<gpui::AnyElement> = Vec::new();
        if confirm_only {
        } else if multiline {
            parts.push(field.into_any_element());
            if has_choices {
                parts.push(choices.into_any_element());
            }
            if !self.models.is_empty() {
                let model = self.models.get(self.model).map(|m| m.1.clone()).unwrap_or_default();
                let subagent = self.subagents.get(self.subagent).map(|m| m.1.clone()).unwrap_or_default();
                parts.push(
                    div()
                        .flex()
                        .flex_wrap()
                        .gap_1p5()
                        .child(crate::ui::picker("dialog-model", Some(crate::ui::Icon::Bot), model, "alt-m", &theme).on_click(cx.listener(|this, _, _, cx| this.cycle_model(cx))))
                        .child(crate::ui::picker("dialog-subagents", None, subagent, "alt-g", &theme).on_click(cx.listener(|this, _, _, cx| this.cycle_subagent(cx))))
                        .into_any_element(),
                );
            }
        } else {
            if has_choices {
                parts.push(choices.into_any_element());
            }
            parts.push(
                div()
                    .flex()
                    .flex_col()
                    .gap_1p5()
                    .when_some(field_label, |d, label| d.child(div().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(label)))
                    .child(field)
                    .when_some(self.hint.clone(), |d, hint| d.child(div().text_size(px(12.)).text_color(theme.faint).child(hint)))
                    .into_any_element(),
            );
        }
        div()
            .key_context("Dialog")
            .when(confirm_only, |d| {
                d.track_focus(&self.confirm_focus).on_key_down(cx.listener(|this, event: &gpui::KeyDownEvent, _, cx| match event.keystroke.key.as_str() {
                    "enter" => this.confirm(cx),
                    "escape" => cx.emit(DialogEvent::Dismiss),
                    _ => {}
                }))
            })
            .on_action(cx.listener(|this, _: &NextChoice, _, cx| this.cycle(1, cx)))
            .on_action(cx.listener(|this, _: &PreviousChoice, _, cx| this.cycle(-1, cx)))
            .on_action(cx.listener(|this, _: &NextModel, _, cx| this.cycle_model(cx)))
            .on_action(cx.listener(|this, _: &NextSubagentModel, _, cx| this.cycle_subagent(cx)))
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
                            .danger(danger)
                            .disabled(matches!(self.kind, Kind::NewSession) && self.choices.is_empty())
                            .on_click(cx.listener(|this, _, _, cx| this.confirm(cx))),
                    ),
            )
    }
}

pub fn valid_name(name: &str) -> bool {
    name.len() <= 40
        && name.chars().any(|c| c.is_ascii_lowercase())
        && name.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
        && !name.starts_with('-')
        && !name.ends_with('-')
}
