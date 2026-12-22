use gpui::{
    App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString,
    Subscription, Window, actions, div, prelude::*, px,
};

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
    Rename { sandbox_id: String, name: String },
    Fork { sandbox_id: String, name: String },
    Delete { sandbox_id: String },
    Power { sandbox_id: String, restart: bool },
    FromTemplate { template: String, name: String },
    Confirmed,
    Dismiss,
}

#[derive(Clone)]
pub struct Choice {
    pub label: SharedString,
    pub detail: SharedString,
}

pub enum Kind {
    Rename { sandbox_id: String, current: String },
    Fork { sandbox_id: String, name: String, running: bool },
    Delete { sandbox_id: String, name: String, offline_worker: Option<String> },
    Power { sandbox_id: String, name: String, restart: bool },
    FromTemplate { template: String },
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
    opened_at: std::time::Instant,
    _subscription: Subscription,
}

impl EventEmitter<DialogEvent> for Dialog {}

impl Dialog {
    fn build(kind: Kind, input: Entity<TextInput>, choices: Vec<Choice>, selected: usize, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let subscription = cx.subscribe_in(&input, window, |this: &mut Self, input, event, _, cx| match event {
            InputEvent::Submit if !this.just_opened() => this.confirm(cx),
            InputEvent::Cancel => cx.emit(DialogEvent::Dismiss),
            InputEvent::Changed if !this.kind.confirm_only() => {
                if this.note.take().is_some() {
                    cx.notify();
                }
                input.update(cx, |input, cx| input.name_in_place(cx))
            }
            _ => {}
        });
        let confirm_focus = cx.focus_handle();
        if kind.confirm_only() {
            confirm_focus.focus(window, cx);
        } else {
            input.read(cx).focus_handle(cx).focus(window, cx);
        }
        Self { kind, input, choices, selected, note: None, hint: None, confirm_focus, opened_at: std::time::Instant::now(), _subscription: subscription }
    }

    fn just_opened(&self) -> bool {
        self.opened_at.elapsed() < std::time::Duration::from_millis(500)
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
        let text = current.clone();
        let input = cx.new(|cx| {
            let mut input = TextInput::new(cx, "New name");
            input.set_text(text, cx);
            input.select_all_text(cx);
            input
        });
        Self::build(Kind::Rename { sandbox_id, current }, input, Vec::new(), 0, window, cx)
    }

    pub fn fork(sandbox_id: String, name: String, running: bool, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let placeholder = crate::parts::fork_name_for(&name);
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
        match &self.kind {
            Kind::Rename { sandbox_id, current } => {
                if let Some(problem) = invalid_name_message(&text) {
                    return self.warn(problem, cx);
                }
                if text == current.trim() {
                    return cx.emit(DialogEvent::Dismiss);
                }
                cx.emit(DialogEvent::Rename { sandbox_id: sandbox_id.clone(), name: text });
            }
            Kind::Fork { sandbox_id, .. } => {
                if let Some(problem) = invalid_name_message(&text).filter(|_| !text.is_empty()) {
                    return self.warn(problem, cx);
                }
                cx.emit(DialogEvent::Fork { sandbox_id: sandbox_id.clone(), name: text })
            }
            Kind::Delete { sandbox_id, .. } => cx.emit(DialogEvent::Delete { sandbox_id: sandbox_id.clone() }),
            Kind::Power { sandbox_id, restart, .. } => cx.emit(DialogEvent::Power { sandbox_id: sandbox_id.clone(), restart: *restart }),
            Kind::FromTemplate { template } => {
                if let Some(problem) = invalid_name_message(&text).filter(|_| !text.is_empty()) {
                    return self.warn(problem, cx);
                }
                cx.emit(DialogEvent::FromTemplate { template: template.clone(), name: text })
            }
            Kind::Confirm { .. } => cx.emit(DialogEvent::Confirmed),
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
        };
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
                    "enter" if !event.is_held && !this.just_opened() => this.confirm(cx),
                    "escape" => cx.emit(DialogEvent::Dismiss),
                    _ => {}
                }))
            })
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
                    .child(div().text_size(px(11.5)).text_color(theme.faint).child(""))
                    .child(div().flex_1())
                    .child(button("dialog-cancel", "Cancel").on_click(cx.listener(|_, _, _, cx| cx.emit(DialogEvent::Dismiss))))
                    .child(
                        button("dialog-confirm", action)
                            .primary()
                            .danger(danger)
                            .on_click(cx.listener(|this, _, _, cx| this.confirm(cx))),
                    ),
            )
            .into_any_element()
    }
}

pub fn invalid_name_message(value: &str) -> Option<&'static str> {
    let name = value.trim();
    if name.is_empty() {
        Some("Enter a name.")
    } else if !name.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-') {
        Some("Use only lowercase letters, digits and dashes.")
    } else if name.starts_with('-') || name.ends_with('-') {
        Some("A name can’t start or end with a dash.")
    } else if !name.chars().any(|c| c.is_ascii_lowercase()) {
        Some("A name needs at least one letter.")
    } else if name.chars().count() > 40 {
        Some("Use at most 40 characters.")
    } else {
        None
    }
}

#[cfg(test)]
mod tests {
    use super::invalid_name_message;

    #[test]
    fn says_what_is_wrong_with_a_refused_name() {
        assert_eq!(invalid_name_message(" "), Some("Enter a name."));
        assert_eq!(invalid_name_message("web.app"), Some("Use only lowercase letters, digits and dashes."));
        assert_eq!(invalid_name_message("-web"), Some("A name can’t start or end with a dash."));
        assert_eq!(invalid_name_message("123"), Some("A name needs at least one letter."));
        assert_eq!(invalid_name_message(&"a".repeat(41)), Some("Use at most 40 characters."));
        assert_eq!(invalid_name_message("web-2"), None);
    }
}
