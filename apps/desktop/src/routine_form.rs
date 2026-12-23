use gpui::{AnyElement, Context, Entity, FocusHandle, Focusable, FontWeight, SharedString, Subscription, WeakEntity, Window, div, prelude::*, px};
use serde_json::{Value, json};

use crate::api::{self, Routine};
use crate::input::{InputEvent, TextInput};
use crate::modals::{field, frame};
use crate::parts;
use crate::routines_page::{clip_words, routine_label, upper_first};
use crate::store::Store;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{Icon, button};
use crate::workspace::{Route, Workspace};

const REPEATS: [(&str, &str); 10] = [
    ("once", "Once"),
    ("hourly", "Every hour"),
    ("daily", "Every day"),
    ("weekdays", "Every weekday"),
    ("weekly", "Every week"),
    ("monthly", "Every month"),
    ("interval", "Every…"),
    ("webhook", "When a link is called"),
    ("custom", "Custom…"),
    ("manual", "Only when run by hand"),
];

const EACH_RUN: [(&str, &str); 3] = [("session", "Starts a new session"), ("fork", "Uses a fresh copy of the sandbox"), ("template", "Uses a new sandbox from a template")];

const WEEKDAYS: [&str; 7] = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

#[derive(Clone, Copy, PartialEq)]
enum Mode {
    Create,
    Duplicate,
    Edit,
}

pub fn title_from_prompt(prompt: &str) -> String {
    let trimmed = prompt.trim();
    let mut first = String::new();
    let mut chars = trimmed.chars().peekable();
    while let Some(c) = chars.next() {
        if c == '\n' {
            break;
        }
        first.push(c);
        if ".!?".contains(c) && chars.peek().is_some_and(|n| n.is_whitespace()) {
            break;
        }
    }
    let first = first.trim_end_matches(['.', '!', '?']).to_string();
    let clause = first.split([',', ';', ':']).next().unwrap_or_default().to_string();
    let source = if first.chars().count() > 40 && (12..=40).contains(&clause.chars().count()) { clause } else { first };
    upper_first(&clip_words(&source, 40))
}

fn wall_time(iso: &str, zone: &str) -> String {
    iso.parse::<jiff::Timestamp>().map(|t| t.to_zoned(parts::zone(zone)).strftime("%Y-%m-%d %H:%M").to_string()).unwrap_or_default()
}

fn wall_to_iso(wall: &str, zone: &str) -> Option<String> {
    let text = wall.trim().replace('T', " ");
    let civil = jiff::civil::DateTime::strptime("%Y-%m-%d %H:%M", &text).ok()?;
    let zoned = civil.to_zoned(parts::zone(zone)).ok()?;
    Some(zoned.timestamp().to_string())
}

fn past_once_problem(triggers: &[Value], now: i64) -> Option<String> {
    triggers
        .iter()
        .filter(|t| t["kind"] == "once")
        .filter_map(|t| t["at"].as_str().and_then(crate::time::parse_rfc3339))
        .any(|at| at <= now)
        .then(|| "That time has already passed. Pick a time in the future.".to_string())
}

fn soon(zone: &str) -> String {
    let now = jiff::Timestamp::now().as_second();
    let at = ((now + 3600 + 899) / 900) * 900;
    jiff::Timestamp::from_second(at).map(|t| t.to_zoned(parts::zone(zone)).strftime("%Y-%m-%d %H:%M").to_string()).unwrap_or_default()
}

fn clock_ok(time: &str) -> Option<(u32, u32)> {
    let (h, m) = time.trim().split_once(':')?;
    let (h, m) = (h.parse::<u32>().ok()?, m.parse::<u32>().ok()?);
    (h <= 23 && m <= 59 && time.trim().len() >= 4).then_some((h, m))
}

fn cron_problem(cron: &str) -> Option<String> {
    let fields: Vec<&str> = cron.split_whitespace().collect();
    if fields.len() != 5 {
        return Some("A custom schedule needs five cron fields, like 0 9 * * 1-5.".into());
    }
    let limits = [("Minute", 0, 59), ("Hour", 0, 23), ("Day of month", 1, 31), ("Month", 1, 12), ("Day of week", 0, 7)];
    for (field, (name, min, max)) in fields.iter().zip(limits) {
        for number in field.split([',', '-', '/']).filter_map(|p| p.parse::<u32>().ok()) {
            if number < min || number > max {
                return Some(format!("{name} must be {min}–{max} in a cron schedule, not {number}."));
            }
        }
    }
    let small_step = fields[0].strip_prefix("*/").and_then(|n| n.parse::<u32>().ok()).is_some_and(|n| n < 5);
    if (fields[0] == "*" || small_step) && fields[1] == "*" {
        return Some("Runs must be at least 5 minutes apart.".into());
    }
    if let (Some(days), Some(months)) = (cron_values(fields[2], 1, 31), cron_values(fields[3], 1, 12)) {
        let any_weekday = fields[4] == "*" || fields[4] == "?";
        if any_weekday && !months.iter().any(|month| days.iter().any(|day| *day <= LONGEST_MONTH[(*month as usize).clamp(1, 12) - 1])) {
            return Some(format!("No month in this schedule has day {}, so it would never run.", days.iter().min().copied().unwrap_or(31)));
        }
    }
    None
}

const LONGEST_MONTH: [u32; 12] = [31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];

fn cron_values(field: &str, min: u32, max: u32) -> Option<Vec<u32>> {
    if field == "*" || field == "?" {
        return None;
    }
    let mut values = Vec::new();
    for item in field.split(',') {
        let (range, step) = match item.split_once('/') {
            Some((range, step)) => (range, Some(step.parse::<u32>().ok()?)),
            None => (item, None),
        };
        let (from, to) = match range.split_once('-') {
            Some((from, to)) => (from.parse::<u32>().ok()?, to.parse::<u32>().ok()?),
            None if range == "*" => (min, max),
            None => {
                let from = range.parse::<u32>().ok()?;
                (from, if step.is_some() { max } else { from })
            }
        };
        let every = step.filter(|n| *n > 0).unwrap_or(1);
        values.extend((from..=to).step_by(every as usize));
    }
    Some(values)
}

fn interval_problem(every: &str) -> Option<String> {
    let text = every.trim();
    let mut seconds = 0u64;
    let mut number = String::new();
    let mut units = 0;
    for c in text.chars() {
        if c.is_ascii_digit() {
            number.push(c);
            continue;
        }
        let Ok(amount) = number.parse::<u64>() else { return Some("Write the interval like 30m, 2h or 1d.".into()) };
        number.clear();
        seconds += amount
            * match c {
                'd' => 86_400,
                'h' => 3600,
                'm' => 60,
                _ => return Some("Write the interval like 30m, 2h or 1d.".into()),
            };
        units += 1;
    }
    if units == 0 || !number.is_empty() {
        return Some("Write the interval like 30m, 2h or 1d.".into());
    }
    (seconds < 300).then(|| "Runs must be at least 5 minutes apart.".into())
}

pub struct RoutineForm {
    workspace: WeakEntity<Workspace>,
    store: Entity<Store>,
    mode: Mode,
    original: Option<Routine>,
    zone: String,
    prompt: Entity<TextInput>,
    name: Entity<TextInput>,
    time: Entity<TextInput>,
    minute: Entity<TextInput>,
    monthday: Entity<TextInput>,
    once: Entity<TextInput>,
    every: Entity<TextInput>,
    cron: Entity<TextInput>,
    name_touched: bool,
    repeat: String,
    weekday: usize,
    each: String,
    sandbox: String,
    template: String,
    active: bool,
    pending: bool,
    error: Option<String>,
    error_from_draft: bool,
    _subscriptions: Vec<Subscription>,
}

impl RoutineForm {
    pub fn saving(&self) -> bool {
        self.pending
    }

    fn new(workspace: WeakEntity<Workspace>, store: Entity<Store>, routine: Option<Routine>, duplicate: bool, zone: String, cx: &mut Context<Self>) -> Self {
        let mode = match (&routine, duplicate) {
            (None, _) => Mode::Create,
            (Some(_), true) => Mode::Duplicate,
            (Some(_), false) => Mode::Edit,
        };
        let text = |cx: &mut Context<Self>, placeholder: &str, value: String| {
            cx.new(|cx| {
                let mut input = TextInput::new(cx, placeholder.to_string());
                input.set_text(value, cx);
                input
            })
        };
        let own_zone = routine.as_ref().map(|r| r.timezone.clone()).filter(|z| !z.is_empty()).unwrap_or_else(|| zone.clone());
        let mut repeat = "weekdays".to_string();
        let (mut time, mut minute, mut weekday, mut monthday) = ("09:00".to_string(), "0".to_string(), 1usize, "1".to_string());
        let (mut once, mut every, mut cron) = (soon(&zone), "2h".to_string(), "0 9 * * 1-5".to_string());
        let (mut each, mut sandbox, mut template) = ("session".to_string(), String::new(), String::new());
        let mut active = true;
        let mut title = String::new();
        let mut prompt_text = String::new();
        if let Some(routine) = &routine {
            prompt_text = routine.prompt.clone();
            title = if duplicate { format!("{} (copy)", routine_label(routine)) } else { routine_label(routine) };
            active = !duplicate && routine.status != "paused";
            let kind = routine.place.as_ref().and_then(|p| p.get("kind")).and_then(|v| v.as_str()).unwrap_or("sandbox");
            let place = |key: &str| routine.place.as_ref().and_then(|p| p.get(key)).and_then(|v| v.as_str()).unwrap_or_default().to_string();
            if routine.action == "message" {
                each = "message".into();
            } else if kind == "template" {
                each = "template".into();
                template = if routine.place_name.is_empty() { place("template") } else { routine.place_name.clone() };
            } else {
                each = if kind == "fork" { "fork".into() } else { "session".into() };
                sandbox = if routine.place_name.is_empty() { place("sandbox") } else { routine.place_name.clone() };
            }
            repeat = match routine.triggers.len() {
                _ if routine.triggers.iter().any(|t| t.kind == "github") => "several".into(),
                0 => "manual".into(),
                1 => {
                    let only = &routine.triggers[0];
                    match only.kind.as_str() {
                        "once" => {
                            once = only.at.as_deref().map(|at| wall_time(at, &own_zone)).unwrap_or_default();
                            "once".into()
                        }
                        "interval" => {
                            every = only.every.clone();
                            "interval".into()
                        }
                        "webhook" => "webhook".into(),
                        _ => {
                            cron = only.cron.clone();
                            let fields: Vec<&str> = only.cron.split_whitespace().collect();
                            let num = |s: &str| s.parse::<u32>().ok();
                            match fields.as_slice() {
                                [m, "*", "*", "*", "*"] if num(m).is_some() => {
                                    minute = m.to_string();
                                    "hourly".into()
                                }
                                [m, h, dom, "*", dow] if num(m).is_some() && num(h).is_some() => {
                                    time = format!("{:02}:{:02}", num(h).unwrap_or(9), num(m).unwrap_or(0));
                                    match (*dom, *dow) {
                                        ("*", "*") => "daily".into(),
                                        ("*", "1-5") => "weekdays".into(),
                                        ("*", d) if num(d).is_some_and(|d| d <= 7) => {
                                            weekday = (num(d).unwrap_or(1) % 7) as usize;
                                            "weekly".into()
                                        }
                                        (d, "*") if num(d).is_some_and(|d| (1..=31).contains(&d)) => {
                                            monthday = d.to_string();
                                            "monthly".into()
                                        }
                                        _ => "custom".into(),
                                    }
                                }
                                _ => "custom".into(),
                            }
                        }
                    }
                }
                _ => "several".into(),
            };
        }
        if sandbox.is_empty() && each != "template" && each != "message" {
            let store_ref = store.read(cx);
            let mut usable: Vec<&api::Sandbox> = store_ref.sandboxes.iter().filter(|s| s.access != "view").collect();
            usable.sort_by_key(|s| (!s.running(), s.name.clone()));
            sandbox = usable.first().map(|s| s.name.clone()).unwrap_or_default();
        }
        let prompt = cx.new(|cx| {
            let mut input = TextInput::new(cx, "Check CI on main. If anything is red, find the failing test and tell me what broke and why.").multiline(8);
            input.set_text(prompt_text, cx);
            input
        });
        let name = text(cx, "Named after what Claude should do", title);
        let time_input = text(cx, "09:00", time);
        let minute_input = text(cx, "0", minute);
        let monthday_input = text(cx, "1", monthday);
        let once_input = text(cx, "2026-12-24 09:00", once);
        let every_input = text(cx, "2h", every);
        let cron_input = text(cx, "0 9 * * 1-5", cron);
        let mut subscriptions = Vec::new();
        for input in [&prompt, &time_input, &minute_input, &monthday_input, &once_input, &every_input, &cron_input] {
            subscriptions.push(cx.subscribe(input, |this: &mut Self, _, event: &InputEvent, cx| match event {
                InputEvent::Cancel => this.close(cx),
                InputEvent::Submit | InputEvent::SubmitInterrupt => this.submit(cx),
                _ => cx.notify(),
            }));
        }
        subscriptions.push(cx.subscribe(&name, |this: &mut Self, _, event: &InputEvent, cx| match event {
            InputEvent::Cancel => this.close(cx),
            InputEvent::Submit => this.submit(cx),
            InputEvent::Changed => {
                this.name_touched = !this.name.read(cx).text().trim().is_empty();
                cx.notify();
            }
            _ => cx.notify(),
        }));
        store.update(cx, |store, cx| {
            if !store.templates_loaded {
                store.load_templates(cx);
            }
        });
        Self {
            workspace,
            store,
            mode,
            name_touched: routine.is_some(),
            original: routine,
            zone: own_zone,
            prompt,
            name,
            time: time_input,
            minute: minute_input,
            monthday: monthday_input,
            once: once_input,
            every: every_input,
            cron: cron_input,
            repeat,
            weekday,
            each,
            sandbox,
            template,
            active,
            pending: false,
            error: None,
            error_from_draft: false,
            _subscriptions: subscriptions,
        }
    }

    fn value(&self, input: &Entity<TextInput>, cx: &gpui::App) -> String {
        input.read(cx).text().trim().to_string()
    }

    fn title(&self, cx: &gpui::App) -> String {
        let typed = self.value(&self.name, cx);
        if self.name_touched && !typed.is_empty() { typed } else { title_from_prompt(self.prompt.read(cx).text()) }
    }

    fn cron_for(&self, cx: &gpui::App) -> String {
        let (hour, minute) = clock_ok(&self.value(&self.time, cx)).unwrap_or((9, 0));
        match self.repeat.as_str() {
            "hourly" => format!("{} * * * *", self.value(&self.minute, cx).parse::<u32>().unwrap_or(0).min(59)),
            "daily" => format!("{minute} {hour} * * *"),
            "weekdays" => format!("{minute} {hour} * * 1-5"),
            "weekly" => format!("{minute} {hour} * * {}", self.weekday),
            "monthly" => format!("{minute} {hour} {} * *", self.value(&self.monthday, cx).parse::<u32>().unwrap_or(1).clamp(1, 31)),
            _ => self.value(&self.cron, cx),
        }
    }

    fn keep_id(&self, kind: &str) -> Option<String> {
        if self.mode == Mode::Duplicate {
            return None;
        }
        let triggers = &self.original.as_ref()?.triggers;
        (triggers.len() == 1 && triggers[0].kind == kind).then(|| triggers[0].id.clone())
    }

    fn triggers(&self, cx: &gpui::App) -> Vec<Value> {
        let with_id = |mut value: Value, kind: &str| {
            if let Some(id) = self.keep_id(kind) {
                value["id"] = json!(id);
            }
            value
        };
        match self.repeat.as_str() {
            "manual" => vec![],
            "several" => self
                .original
                .as_ref()
                .map(|r| {
                    r.triggers
                        .iter()
                        .map(|t| {
                            let mut value = match t.kind.as_str() {
                                "once" => json!({ "kind": "once", "at": t.at }),
                                "cron" => json!({ "kind": "cron", "cron": t.cron }),
                                "interval" => json!({ "kind": "interval", "every": t.every }),
                                "github" => json!({ "kind": "github", "repo": t.repo, "events": t.events, "branch": t.branch }),
                                _ => json!({ "kind": "webhook" }),
                            };
                            if self.mode == Mode::Edit {
                                value["id"] = json!(t.id);
                            }
                            value
                        })
                        .collect()
                })
                .unwrap_or_default(),
            "once" => vec![with_id(json!({ "kind": "once", "at": wall_to_iso(&self.value(&self.once, cx), &self.zone) }), "once")],
            "interval" => vec![with_id(json!({ "kind": "interval", "every": self.value(&self.every, cx) }), "interval")],
            "webhook" => vec![with_id(json!({ "kind": "webhook" }), "webhook")],
            _ => vec![with_id(json!({ "kind": "cron", "cron": self.cron_for(cx) }), "cron")],
        }
    }

    fn problem(&self, cx: &gpui::App) -> Option<String> {
        if self.prompt.read(cx).text().trim().is_empty() {
            return Some("Write what Claude should do.".into());
        }
        match self.repeat.as_str() {
            "once" if wall_to_iso(&self.value(&self.once, cx), &self.zone).is_none() => return Some("Pick a date and time for the one-time run.".into()),
            "daily" | "weekdays" | "weekly" | "monthly" if clock_ok(&self.value(&self.time, cx)).is_none() => return Some("Pick a time of day.".into()),
            "custom" => {
                if let Some(problem) = cron_problem(&self.value(&self.cron, cx)) {
                    return Some(problem);
                }
            }
            "interval" => {
                if let Some(problem) = interval_problem(&self.value(&self.every, cx)) {
                    return Some(problem);
                }
            }
            _ => {}
        }
        match self.each.as_str() {
            "template" if self.template.is_empty() => Some("Pick a template.".into()),
            "session" | "fork" if self.sandbox.is_empty() => Some("Pick a sandbox.".into()),
            _ => None,
        }
    }

    fn input(&self, cx: &gpui::App) -> Value {
        let mut body = json!({
            "title": self.title(cx),
            "prompt": self.prompt.read(cx).text(),
            "action": if self.each == "message" { "message" } else { "start" },
            "triggers": self.triggers(cx),
            "timezone": self.zone,
        });
        let original = self.original.as_ref();
        body["policy"] = original.and_then(|r| r.policy.clone()).unwrap_or_else(|| {
            json!({ "overlap": "skip", "catchup": "once", "catchupWindow": "6h", "maxRunsPerDay": 48, "timeout": "60m", "pauseAfterFailures": 3, "tries": 1, "retryAfter": "10m" })
        });
        if self.each == "message" {
            if let Some(session) = original.and_then(|r| r.session.clone()) {
                body["session"] = json!({ "sandboxName": session.sandbox_name, "claudeId": session.claude_id });
            }
        } else {
            body["place"] = if self.each == "template" { json!({ "kind": "template", "template": self.template }) } else { json!({ "kind": if self.each == "fork" { "fork" } else { "sandbox" }, "sandbox": self.sandbox }) };
            let mut session_opts = original.and_then(|r| r.session_opts.clone()).unwrap_or_else(|| json!({}));
            if let Some(opts) = session_opts.as_object_mut() {
                opts.remove("subagentModel");
            }
            body["sessionOpts"] = session_opts;
        }
        if self.mode != Mode::Edit && !self.active {
            body["status"] = json!("paused");
        }
        body
    }

    fn draft_problem(&self, cx: &gpui::App) -> Option<String> {
        self.problem(cx).or_else(|| if self.mode == Mode::Edit { None } else { past_once_problem(&self.triggers(cx), crate::time::now()) })
    }

    fn submit(&mut self, cx: &mut Context<Self>) {
        if self.pending {
            return;
        }
        if let Some(problem) = self.draft_problem(cx) {
            self.error = Some(problem);
            self.error_from_draft = true;
            cx.notify();
            return;
        }
        self.pending = true;
        self.error = None;
        self.error_from_draft = false;
        let body = self.input(cx);
        let edit = self.mode == Mode::Edit;
        let path = match (&self.original, edit) {
            (Some(routine), true) => format!("/api/v1/routines/{}", api::escape(&routine.id)),
            _ => "/api/v1/routines".to_string(),
        };
        let task = parts::request(&self.store, cx, move |c| if edit { c.patch::<Routine>(&path, body) } else { c.post::<Routine>(&path, body) });
        let workspace = self.workspace.clone();
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.pending = false;
                match result {
                    Ok(routine) => {
                        if let Some(url) = routine.triggers.iter().find_map(|t| t.url.clone().map(|u| (t.id.clone(), u))) {
                            workspace.update(cx, |w, _| w.routine_ui.revealed.insert(url.0, url.1)).ok();
                        }
                        let id = routine.id.clone();
                        workspace.update(cx, |w, cx| w.upsert_routine(routine, cx)).ok();
                        if edit {
                            this.store.update(cx, |store, cx| store.toast("Routine saved", None, false, cx));
                        }
                        let workspace = workspace.clone();
                        cx.defer(move |cx| {
                            if let Some(window) = cx.active_window().or_else(|| cx.windows().first().copied()) {
                                window
                                    .update(cx, |_, window, cx| {
                                        workspace
                                            .update(cx, |w, cx| {
                                                w.dismiss_modal(window, cx);
                                                if !edit {
                                                    w.navigate(Route::Routine(id), window, cx);
                                                }
                                            })
                                            .ok()
                                    })
                                    .ok();
                            }
                        });
                    }
                    Err(error) => this.error = Some(api::failure_message(if edit { "Could not save the routine" } else { "Could not create the routine" }, &error)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn close(&mut self, cx: &mut Context<Self>) {
        if self.pending {
            return;
        }
        let workspace = self.workspace.clone();
        cx.defer(move |cx| {
            if let Some(window) = cx.active_window().or_else(|| cx.windows().first().copied()) {
                window.update(cx, |_, window, cx| workspace.update(cx, |workspace, cx| workspace.dismiss_modal(window, cx)).ok()).ok();
            }
        });
    }

    fn chip(&self, id: impl Into<SharedString>, label: impl Into<SharedString>, selected: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
        div()
            .id(gpui::ElementId::Name(id.into()))
            .px_2p5()
            .h(px(28.))
            .flex()
            .items_center()
            .rounded(px(7.))
            .border_1()
            .border_color(if selected { theme.focus_ring } else { theme.border_strong })
            .bg(if selected { theme.selected } else { theme.app })
            .text_size(px(12.5))
            .text_color(if selected { theme.text } else { theme.muted })
            .cursor_pointer()
            .hover(|s| s.bg(theme.hover))
            .child(label.into())
    }

    fn small_field(&self, label: &'static str, input: &Entity<TextInput>, width: f32, window: &Window, theme: &Theme, cx: &gpui::App) -> gpui::Div {
        let focused = input.read(cx).focus_handle(cx).is_focused(window);
        div().flex().items_center().gap_2().child(parts::hint(label, theme)).child(div().w(px(width)).child(field(input, focused, false, theme).py_1()))
    }
}

impl Focusable for RoutineForm {
    fn focus_handle(&self, cx: &gpui::App) -> FocusHandle {
        self.prompt.read(cx).focus_handle(cx)
    }
}

impl Render for RoutineForm {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        if self.error_from_draft {
            self.error = self.draft_problem(cx);
            self.error_from_draft = self.error.is_some();
        }
        let theme = *cx.theme();
        let title = match self.mode {
            Mode::Create => "New routine",
            Mode::Duplicate => "Duplicate routine",
            Mode::Edit => "Edit routine",
        };
        let prompt_focused = self.prompt.read(cx).focus_handle(cx).is_focused(window);
        let name_focused = self.name.read(cx).focus_handle(cx).is_focused(window);
        let derived = title_from_prompt(self.prompt.read(cx).text());
        let placeholder = if derived.is_empty() { "Named after what Claude should do".to_string() } else { derived };
        self.name.update(cx, |input, cx| input.set_placeholder(placeholder, cx));
        let mut repeats = div().flex().flex_wrap().gap_1p5();
        let mut options: Vec<(&str, &str)> = REPEATS.to_vec();
        if self.repeat == "several" {
            let github_only = self.original.as_ref().is_some_and(|r| !r.triggers.is_empty() && r.triggers.iter().all(|t| t.kind == "github"));
            options.push(("several", if github_only { "On GitHub events" } else { "Several triggers" }));
        }
        for (key, label) in options {
            let key_owned = key.to_string();
            repeats = repeats.child(self.chip(format!("repeat-{key}"), label, self.repeat == key, &theme).on_click(cx.listener(move |this, _, _, cx| {
                this.repeat = key_owned.clone();
                cx.notify();
            })));
        }
        let mut detail = div().flex().flex_wrap().items_center().gap_3();
        match self.repeat.as_str() {
            "once" => detail = detail.child(self.small_field("on", &self.once, 170., window, &theme, cx)),
            "hourly" => detail = detail.child(self.small_field("at minute", &self.minute, 60., window, &theme, cx)),
            "daily" | "weekdays" => detail = detail.child(self.small_field("at", &self.time, 80., window, &theme, cx)),
            "weekly" => {
                let mut days = div().flex().items_center().gap_1().child(parts::hint("on", &theme));
                for (i, day) in WEEKDAYS.iter().enumerate() {
                    days = days.child(self.chip(format!("weekday-{i}"), day[..3].to_string(), self.weekday == i, &theme).on_click(cx.listener(move |this, _, _, cx| {
                        this.weekday = i;
                        cx.notify();
                    })));
                }
                detail = detail.child(days).child(self.small_field("at", &self.time, 80., window, &theme, cx));
            }
            "monthly" => detail = detail.child(self.small_field("on the", &self.monthday, 60., window, &theme, cx)).child(self.small_field("at", &self.time, 80., window, &theme, cx)),
            "interval" => detail = detail.child(self.small_field("every", &self.every, 90., window, &theme, cx)),
            "custom" => detail = detail.child(self.small_field("cron", &self.cron, 200., window, &theme, cx)),
            "webhook" => detail = detail.child(parts::hint("Each call to the routine’s link starts a run. The link is shown once, after you create it.", &theme)),
            "several" => detail = detail.child(parts::hint(self.original.as_ref().map(|r| crate::routines_page::describe_when(r, &self.zone)).unwrap_or_default(), &theme)),
            _ => detail = detail.child(parts::hint("It runs only when you press Run now.", &theme)),
        }
        let mut where_field = div().flex().flex_col().gap_2().child(parts::label("Where", &theme));
        if self.each == "message" {
            let session = self.original.as_ref().and_then(|r| r.session.clone());
            where_field = where_field
                .child(div().text_size(px(13.)).text_color(theme.text).child(session.map(|s| if s.title.trim().is_empty() { format!("A session in {}", s.sandbox_name) } else { format!("\u{201c}{}\u{201d} in {}", s.title.trim(), s.sandbox_name) }).unwrap_or_else(|| "A deleted session".into())))
                .child(parts::hint("Each run arrives in that session as a new message, queued if Claude is busy.", &theme));
        } else {
            let mut kinds = div().flex().flex_wrap().gap_1p5();
            for (key, label) in EACH_RUN {
                let key_owned = key.to_string();
                kinds = kinds.child(self.chip(format!("each-{key}"), label, self.each == key, &theme).on_click(cx.listener(move |this, _, _, cx| {
                    this.each = key_owned.clone();
                    cx.notify();
                })));
            }
            where_field = where_field.child(kinds);
            let mut places = div().flex().flex_wrap().gap_1p5();
            if self.each == "template" {
                let templates: Vec<String> = self.store.read(cx).templates.iter().filter(|t| t.version > 0).map(|t| t.name.clone()).collect();
                if templates.is_empty() {
                    where_field = where_field.child(parts::hint("Save a sandbox as a template first, from its page or with ent template save.", &theme));
                }
                for name in templates {
                    let picked = name.clone();
                    places = places.child(self.chip(format!("template-{name}"), name.clone(), self.template == name, &theme).on_click(cx.listener(move |this, _, _, cx| {
                        this.template = picked.clone();
                        cx.notify();
                    })));
                }
            } else {
                let mut names: Vec<String> = self.store.read(cx).sandboxes.iter().filter(|s| s.access != "view").map(|s| s.name.clone()).collect();
                names.sort();
                for name in names {
                    let picked = name.clone();
                    places = places.child(self.chip(format!("sandbox-{name}"), name.clone(), self.sandbox == name, &theme).on_click(cx.listener(move |this, _, _, cx| {
                        this.sandbox = picked.clone();
                        cx.notify();
                    })));
                }
            }
            let hint = match self.each.as_str() {
                "fork" => "Each run gets a fresh copy of this sandbox, so runs never disturb your work.",
                "template" => "Each run gets a new sandbox from the template\u{2019}s newest version.",
                _ => "A new Claude session in this sandbox each time. It is started if it is off.",
            };
            where_field = where_field.child(places).child(parts::hint(hint, &theme));
        }
        let footer_left: AnyElement = if self.mode == Mode::Edit {
            div().into_any_element()
        } else {
            div()
                .flex()
                .items_center()
                .gap_2()
                .child(parts::switch("routine-form-active", self.active, false, &theme).on_click(cx.listener(|this, _, _, cx| {
                    this.active = !this.active;
                    cx.notify();
                })))
                .child(div().text_size(px(13.)).text_color(theme.text).child(if self.active { "Active" } else { "Paused" }))
                .into_any_element()
        };
        let pending = self.pending;
        let zone_note = format!("Times are in {}.", parts::zone_label(&self.zone));
        div().id("routine-form-scroll").max_h(px(720.)).overflow_y_scroll().child(
            frame(title, None, 620., &theme)
                .child(div().flex().flex_col().gap_1p5().child(parts::label("What should Claude do?", &theme)).child(field(&self.prompt, prompt_focused, true, &theme).min_h(px(96.))))
                .child(div().flex().flex_col().gap_2().child(parts::label("When", &theme)).child(repeats).child(detail).when(self.repeat != "manual" && self.repeat != "webhook", |d| d.child(parts::hint(zone_note, &theme))))
                .child(where_field)
                .child(div().flex().flex_col().gap_1p5().child(parts::label("Name", &theme)).child(field(&self.name, name_focused, false, &theme)))
                .when_some(self.error.clone(), |d, error| d.child(div().text_size(px(12.5)).text_color(theme.danger).child(error)))
                .child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .pt_1()
                        .child(footer_left)
                        .child(div().flex_1())
                        .child(button("routine-form-cancel", "Cancel").ghost().disabled(pending).on_click(cx.listener(|this, _, _, cx| this.close(cx))))
                        .child(
                            button("routine-form-submit", if self.mode == Mode::Edit { "Save" } else { "Create routine" })
                                .icon(if self.mode == Mode::Edit { Icon::Check } else { Icon::Plus })
                                .primary()
                                .disabled(pending)
                                .on_click(cx.listener(|this, _, _, cx| this.submit(cx))),
                        ),
                )
                .child(div().font_weight(FontWeight::NORMAL)),
        )
    }
}

impl Workspace {
    pub fn open_routine_form(&mut self, routine: Option<Routine>, duplicate: bool, window: &mut Window, cx: &mut Context<Self>) {
        let workspace = cx.entity().downgrade();
        let store = self.store.clone();
        let zone = self.user_zone(cx);
        let modal = cx.new(|cx| RoutineForm::new(workspace, store, routine, duplicate, zone, cx));
        let focus = modal.read(cx).focus_handle(cx);
        self.open_modal_view(modal.into(), focus, window, cx);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn refuses_a_one_time_run_in_the_past() {
        let at = crate::time::parse_rfc3339("2026-12-18T10:00:00Z").unwrap();
        let triggers = vec![json!({ "kind": "once", "at": "2026-12-18T10:00:00Z" }), json!({ "kind": "cron", "cron": "0 9 * * *" })];
        assert_eq!(past_once_problem(&triggers, at).as_deref(), Some("That time has already passed. Pick a time in the future."));
        assert_eq!(past_once_problem(&triggers, at - 60), None);
    }

    #[test]
    fn checks_schedules_like_the_web() {
        assert_eq!(title_from_prompt("Check CI on main. If anything is red, tell me."), "Check CI on main");
        assert!(cron_problem("0 9 * * 1-5").is_none());
        assert!(cron_problem("* * * * *").is_some());
        assert_eq!(cron_problem("0 9 31 2 *").as_deref(), Some("No month in this schedule has day 31, so it would never run."));
        assert_eq!(cron_problem("0 9 30,31 2 *").as_deref(), Some("No month in this schedule has day 30, so it would never run."));
        assert_eq!(cron_problem("0 9 31 4,6,9,11 *").as_deref(), Some("No month in this schedule has day 31, so it would never run."));
        for cron in ["0 9 29 2 *", "0 9 31 1-12 *", "0 9 31 2 1", "0 9 31 */2 *", "0 9 L 2 *"] {
            assert_eq!(cron_problem(cron), None, "{cron}");
        }
        assert!(interval_problem("2h").is_none());
        assert!(interval_problem("2m").is_some());
        assert!(interval_problem("soon").is_some());
        assert!(wall_to_iso("2026-12-24 09:00", "UTC").is_some_and(|iso| iso.starts_with("2026-12-24T09:00")));
    }
}
