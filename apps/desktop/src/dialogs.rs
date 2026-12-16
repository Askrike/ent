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
    NewSession(crate::store::SessionRequest),
    GoSandboxes,
    NewSandbox { name: String, size: String },
    Rename { sandbox_id: String, name: String },
    Fork { sandbox_id: String, name: String },
    SaveTemplate { sandbox_id: String, name: String },
    Delete { sandbox_id: String },
    Power { sandbox_id: String, restart: bool },
    FromTemplate { template: String, name: String },
    EnvVar { key: String, value: String },
    Confirmed,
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
    Fork { sandbox_id: String },
    SaveTemplate { sandbox_id: String },
    Delete { sandbox_id: String, name: String },
    Power { sandbox_id: String, name: String, restart: bool },
    FromTemplate { template: String },
    EnvVar,
    Confirm { title: String, detail: String, label: String, danger: bool },
}

impl Kind {
    fn confirm_only(&self) -> bool {
        matches!(self, Kind::Power { .. } | Kind::Confirm { .. })
    }
}

pub struct Dialog {
    kind: Kind,
    input: Entity<TextInput>,
    choices: Vec<Choice>,
    selected: usize,
    note: Option<SharedString>,
    confirm_focus: FocusHandle,
    composer: Option<Entity<crate::new_session::NewSession>>,
    _subscription: Subscription,
    _composer_subscription: Option<Subscription>,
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
        Self { kind, input, choices, selected, note: None, confirm_focus, composer: None, _subscription: subscription, _composer_subscription: None }
    }

    pub fn new_session(composer: Entity<crate::new_session::NewSession>, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let input = cx.new(|cx| TextInput::new(cx, ""));
        let mut dialog = Self::build(Kind::NewSession, input, Vec::new(), 0, window, cx);
        dialog._composer_subscription = Some(cx.subscribe(&composer, |_, _, event: &crate::new_session::NewSessionEvent, cx| match event {
            crate::new_session::NewSessionEvent::Start(request) => cx.emit(DialogEvent::NewSession(request.clone())),
            crate::new_session::NewSessionEvent::GoSandboxes => cx.emit(DialogEvent::GoSandboxes),
            crate::new_session::NewSessionEvent::Cancel => cx.emit(DialogEvent::Dismiss),
        }));
        composer.focus_handle(cx).focus(window, cx);
        dialog.composer = Some(composer);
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
            Kind::NewSession => {}
            Kind::NewSandbox => cx.emit(DialogEvent::NewSandbox { name: text, size: choice.unwrap_or_default() }),
            Kind::Rename { sandbox_id } => {
                if text.is_empty() {
                    return;
                }
                cx.emit(DialogEvent::Rename { sandbox_id: sandbox_id.clone(), name: text });
            }
            Kind::Fork { sandbox_id } => cx.emit(DialogEvent::Fork { sandbox_id: sandbox_id.clone(), name: text }),
            Kind::SaveTemplate { sandbox_id } => {
                if text.is_empty() {
                    return self.warn("Give the template a name.", cx);
                }
                cx.emit(DialogEvent::SaveTemplate { sandbox_id: sandbox_id.clone(), name: text });
            }
            Kind::Delete { sandbox_id, name } => {
                if &text != name {
                    return self.warn("Type the sandbox's name exactly to delete it.", cx);
                }
                cx.emit(DialogEvent::Delete { sandbox_id: sandbox_id.clone() });
            }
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
        if let Some(composer) = &self.composer {
            return composer.read(cx).focus_handle(cx);
        }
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
                (format!("Stop {name}?").into(), "This shuts the sandbox down and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept.".into(), "Stop sandbox".into(), "")
            }
            Kind::NewSession => ("New Claude session".into(), "".into(), "Start".into(), "Sandbox"),
            Kind::NewSandbox => ("New sandbox".into(), "A fresh Linux sandbox with Claude Code, Chrome and your GitHub access.".into(), "Create Sandbox".into(), "Size"),
            Kind::Rename { .. } => ("Rename sandbox".into(), "".into(), "Rename".into(), ""),
            Kind::Fork { .. } => ("Fork sandbox".into(), "A new sandbox with a copy of this one's disk. Leave the name empty for a random one.".into(), "Fork".into(), ""),
            Kind::SaveTemplate { .. } => ("Save as template".into(), "New sandboxes can start from a copy of this disk. The sandbox pauses for a moment while it is copied.".into(), "Save Template".into(), ""),
            Kind::Delete { .. } => ("Delete sandbox".into(), "This deletes the sandbox and its disk for good. Type its name to confirm.".into(), "Delete".into(), ""),
            Kind::FromTemplate { .. } => ("New sandbox from template".into(), "Leave the name empty for a random one.".into(), "Create Sandbox".into(), ""),
            Kind::EnvVar => ("Environment variable".into(), "Every sandbox you own sees it within seconds, running ones included. Write NAME=value.".into(), "Save".into(), ""),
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
        let danger = matches!(self.kind, Kind::Confirm { danger: true, .. });
        let mut parts: Vec<gpui::AnyElement> = Vec::new();
        if confirm_only {
        } else {
            if has_choices {
                parts.push(choices.into_any_element());
            }
            parts.push(field.into_any_element());
        }
        if let Some(composer) = self.composer.clone() {
            return div()
                .key_context("Dialog")
                .w(px(720.))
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
                        .items_center()
                        .child(div().flex_1().text_size(px(15.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(title))
                        .child(crate::ui::icon_button("dialog-close", crate::ui::Icon::X, &theme).on_click(cx.listener(|_, _, _, cx| cx.emit(DialogEvent::Dismiss)))),
                )
                .child(composer)
                .into_any_element();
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
                            .disabled(matches!(self.kind, Kind::NewSession) && self.choices.is_empty())
                            .on_click(cx.listener(|this, _, _, cx| this.confirm(cx))),
                    ),
            )
            .into_any_element()
    }
}
