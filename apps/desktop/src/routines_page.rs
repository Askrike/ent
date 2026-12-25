use std::collections::{HashMap, HashSet};
use std::time::Duration;

use gpui::{AnyElement, Context, FontWeight, Hsla, SharedString, Task, Window, div, prelude::*, px};
use serde::Deserialize;
use serde_json::json;

use crate::api::{self, Routine, Run, Trigger};
use crate::parts;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};
use crate::workspace::{Route, Workspace};

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Health {
    pub running: bool,
    pub lag_seconds: f64,
    pub automation_paused: bool,
    #[serde(deserialize_with = "null_list")]
    pub stuck: Vec<String>,
}

fn null_list<'de, D: serde::Deserializer<'de>, T: Deserialize<'de>>(deserializer: D) -> Result<Vec<T>, D::Error> {
    Ok(Option::<Vec<T>>::deserialize(deserializer)?.unwrap_or_default())
}

#[derive(Default)]
pub struct RoutineUi {
    pub id: String,
    pub fetched: Option<Routine>,
    pub runs: Vec<Run>,
    pub runs_loaded: bool,
    pub busy: HashSet<String>,
    pub running: bool,
    pub toggling: bool,
    pub more_open: bool,
    pub list_more_open: bool,
    pub finished_open: bool,
    pub health: Option<Health>,
    pub automation_busy: bool,
    pub revealed: HashMap<String, String>,
    pub secret: Option<String>,
    pub signed: Option<bool>,
    pub signing: bool,
    pub signing_pending: bool,
    pub webhook_open: bool,
    pub menu_closed: Option<std::time::Instant>,
    pub poll: Option<Task<()>>,
    pub tick: Option<Task<()>>,
    pub starting_since: HashMap<String, std::time::Instant>,
}

const STARTING_NOTE_AFTER: Duration = Duration::from_millis(300);

impl RoutineUi {
    fn just_closed(&self) -> bool {
        self.menu_closed.is_some_and(|at| at.elapsed() < Duration::from_millis(300))
    }
}

pub fn fold_skipped_runs(runs: &[Run]) -> Vec<(Run, usize)> {
    let mut entries: Vec<(Run, usize)> = Vec::new();
    for run in runs {
        match entries.last_mut() {
            Some((previous, also)) if run.status == "skipped" && previous.status == "skipped" && run.reason == previous.reason => *also += 1,
            _ => entries.push((run.clone(), 0)),
        }
    }
    entries
}

pub fn upper_first(text: &str) -> String {
    let mut chars = text.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().collect::<String>() + chars.as_str(),
        None => String::new(),
    }
}

pub fn lower_first(text: &str) -> String {
    let mut chars = text.chars();
    match chars.next() {
        Some(first) => first.to_lowercase().collect::<String>() + chars.as_str(),
        None => String::new(),
    }
}

pub fn human_name(name: &str) -> String {
    let words: String = name.chars().map(|c| if c == '-' || c == '_' { ' ' } else { c }).collect();
    let words = words.split_whitespace().collect::<Vec<_>>().join(" ");
    if words.is_empty() { name.to_string() } else { upper_first(&words) }
}

pub fn clip_words(text: &str, limit: usize) -> String {
    let line = text.split_whitespace().collect::<Vec<_>>().join(" ");
    if line.chars().count() <= limit {
        return line;
    }
    let cut: String = line.chars().take(limit + 1).collect();
    let clipped = match cut.rfind(' ') {
        Some(space) if space as f64 > limit as f64 * 0.6 => cut[..space].to_string(),
        _ => line.chars().take(limit).collect(),
    };
    format!("{}…", clipped.trim_end_matches(|c: char| c.is_whitespace() || ",.;:".contains(c)))
}

pub fn routine_label(routine: &Routine) -> String {
    if !routine.title.trim().is_empty() {
        return routine.title.trim().to_string();
    }
    if routine.reminder {
        let words = clip_words(&routine.prompt, 48);
        let starts_with_reminder = words.get(..8).is_some_and(|head| head.eq_ignore_ascii_case("reminder")) && !words[8..].starts_with(|c: char| c.is_alphanumeric() || c == '_');
        return if starts_with_reminder { words } else { format!("Reminder: {words}") };
    }
    human_name(&routine.name)
}

fn pad(value: u32) -> String {
    format!("{value:02}")
}

const WEEKDAY_LONG: [&str; 7] = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const WEEKDAY_SHORT: [&str; 7] = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTH_SHORT: [&str; 12] = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const MONTH_LONG: [&str; 12] = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

fn field_number(text: &str, aliases: &[&str], offset: u32) -> Option<u32> {
    if let Ok(n) = text.parse::<u32>() {
        return Some(n);
    }
    aliases.iter().position(|a| a.eq_ignore_ascii_case(text)).map(|i| i as u32 + offset)
}

fn cron_values(field: &str, min: u32, max: u32, aliases: &[&str], offset: u32) -> Option<Vec<u32>> {
    let mut values = std::collections::BTreeSet::new();
    for piece in field.split(',') {
        let mut parts = piece.split('-');
        let from = field_number(parts.next()?, aliases, offset)?;
        let to = match parts.next() {
            Some(text) => field_number(text, aliases, offset)?,
            None => from,
        };
        if parts.next().is_some() || from > to || from < min || to > max {
            return None;
        }
        for value in from..=to {
            values.insert(if max == 7 && value == 7 { 0 } else { value });
        }
    }
    Some(values.into_iter().collect())
}

pub(crate) fn join_words(items: &[String]) -> String {
    match items.len() {
        0 => String::new(),
        1 => items[0].clone(),
        n => format!("{} and {}", items[..n - 1].join(", "), items[n - 1]),
    }
}

fn spans(values: &[u32], word: impl Fn(u32) -> String) -> String {
    let mut groups: Vec<(u32, u32)> = Vec::new();
    for &value in values {
        match groups.last_mut() {
            Some(last) if value == last.1 + 1 => last.1 = value,
            _ => groups.push((value, value)),
        }
    }
    join_words(&groups.iter().map(|&(a, b)| if a == b { word(a) } else if b == a + 1 { format!("{} and {}", word(a), word(b)) } else { format!("{}–{}", word(a), word(b)) }).collect::<Vec<_>>())
}

fn ordinal(day: u32) -> String {
    let suffix = match (day % 10, day) {
        (1, d) if d != 11 => "st",
        (2, d) if d != 12 => "nd",
        (3, d) if d != 13 => "rd",
        _ => "th",
    };
    format!("{day}{suffix}")
}

pub fn describe_cron(cron: &str) -> String {
    let fallback = format!("Custom schedule (cron {})", cron.trim());
    let fields: Vec<&str> = cron.split_whitespace().collect();
    if fields.len() != 5 {
        return fallback;
    }
    let (minute, hour, day_of_month, month, day_of_week) = (fields[0], fields[1], fields[2], fields[3], fields[4]);
    let every_day = day_of_month == "*" && month == "*" && day_of_week == "*";
    let step = |f: &str| f.strip_prefix("*/").and_then(|n| n.parse::<u32>().ok());
    if let Some(n) = step(minute).filter(|_| hour == "*" && every_day) {
        return if n == 1 { "Every minute".into() } else { format!("Every {n} minutes") };
    }
    if minute == "*" && hour == "*" && every_day {
        return "Every minute".into();
    }
    let Some(mm) = minute.parse::<u32>().ok().filter(|m| *m <= 59).map(pad) else { return fallback };
    if let Some(n) = step(hour).filter(|_| every_day) {
        return if n == 1 { format!("Every hour at :{mm}") } else { format!("Every {n} hours at :{mm}") };
    }
    if hour == "*" && every_day {
        return format!("Every hour at :{mm}");
    }
    let Some(hours) = cron_values(hour, 0, 23, &[], 0) else { return fallback };
    let days = if day_of_month == "*" { None } else { Some(cron_values(day_of_month, 1, 31, &[], 0)) };
    let months = if month == "*" { None } else { Some(cron_values(month, 1, 12, &MONTH_SHORT, 1)) };
    let weekdays = if day_of_week == "*" { None } else { Some(cron_values(day_of_week, 0, 7, &WEEKDAY_SHORT, 0)) };
    if matches!(days, Some(None)) || matches!(months, Some(None)) || matches!(weekdays, Some(None)) {
        return fallback;
    }
    let (days, months, weekdays) = (days.flatten(), months.flatten(), weekdays.flatten());
    if days.is_some() && weekdays.is_some() {
        return fallback;
    }
    let at = format!("at {}", join_words(&hours.iter().map(|h| format!("{}:{mm}", pad(*h))).collect::<Vec<_>>()));
    let month_words = |list: &[u32]| if list.len() == 1 { MONTH_LONG[list[0] as usize - 1].to_string() } else { spans(list, |m| MONTH_SHORT[m as usize - 1].to_string()) };
    if let (Some(days), Some(months)) = (&days, &months) {
        if months.len() == 1 && days.len() == 1 {
            return format!("Every year on {} {} {at}", MONTH_SHORT[months[0] as usize - 1], days[0]);
        }
        if months.len() == 1 {
            return format!("Every day {at}, {} {}", MONTH_SHORT[months[0] as usize - 1], spans(days, |d| d.to_string()));
        }
        return format!("Every month on the {} {at} in {}", spans(days, ordinal), month_words(months));
    }
    let base = if let Some(days) = &days {
        format!("Every month on the {} {at}", spans(days, ordinal))
    } else {
        match &weekdays {
            None => format!("Every day {at}"),
            Some(w) if w.len() == 7 => format!("Every day {at}"),
            Some(w) if w == &[1, 2, 3, 4, 5] => format!("Every weekday {at}"),
            Some(w) if w == &[0, 6] => format!("Every weekend day {at}"),
            Some(w) if w.len() == 1 => format!("Every {} {at}", WEEKDAY_LONG[w[0] as usize]),
            Some(w) => format!("Every {} {at}", join_words(&w.iter().map(|d| WEEKDAY_SHORT[*d as usize].to_string()).collect::<Vec<_>>())),
        }
    };
    match &months {
        Some(months) => format!("{base} in {}", month_words(months)),
        None => base,
    }
}

fn parse_duration(value: &str) -> Option<f64> {
    let text = value.trim();
    if text.is_empty() {
        return None;
    }
    let mut seconds = 0.;
    let mut number = String::new();
    let mut chars = text.chars().peekable();
    let mut any = false;
    while let Some(c) = chars.next() {
        if c.is_ascii_digit() || c == '.' {
            number.push(c);
            continue;
        }
        let amount: f64 = number.parse().ok()?;
        number.clear();
        let unit = match c {
            'd' => 86_400.,
            'h' => 3600.,
            'm' if chars.peek() == Some(&'s') => {
                chars.next();
                0.001
            }
            'm' => 60.,
            's' => 1.,
            _ => return None,
        };
        seconds += amount * unit;
        any = true;
    }
    (number.is_empty() && any).then_some(seconds)
}

fn describe_every(every: &str) -> String {
    let Some(seconds) = parse_duration(every).filter(|s| *s > 0.) else { return format!("Every {every}") };
    for (size, unit) in [(86_400., "day"), (3600., "hour"), (60., "minute")] {
        if seconds % size == 0. {
            let count = seconds / size;
            return if count == 1. { format!("Every {unit}") } else { format!("Every {count:.0} {unit}s") };
        }
    }
    format!("Every {}", parts::format_duration(seconds))
}

fn short_zone(zone: &str) -> String {
    jiff::Timestamp::now().to_zoned(parts::zone(zone)).strftime("%Z").to_string()
}

pub fn describe_trigger(trigger: &Trigger, zone: &str) -> String {
    match trigger.kind.as_str() {
        "once" => match &trigger.at {
            Some(at) => format!("Once, {}", parts::format_when(at, zone)),
            None if !trigger.describe.is_empty() => trigger.describe.clone(),
            None => "Once".into(),
        },
        "cron" => {
            if trigger.cron.is_empty() {
                return if trigger.describe.is_empty() { "On a schedule".into() } else { trigger.describe.clone() };
            }
            let words = describe_cron(&trigger.cron);
            if words.starts_with("Custom schedule") && !trigger.describe.is_empty() { trigger.describe.clone() } else { words }
        }
        "interval" => {
            if trigger.every.is_empty() {
                if trigger.describe.is_empty() { "Every while".into() } else { trigger.describe.clone() }
            } else {
                describe_every(&trigger.every)
            }
        }
        "github" if !trigger.repo.is_empty() => {
            let events = if trigger.events.is_empty() { vec!["push".to_string()] } else { trigger.events.clone() };
            describe_github(&trigger.repo, &events, &trigger.branch)
        }
        "github" if !trigger.describe.is_empty() => trigger.describe.clone(),
        "github" => "On GitHub events".into(),
        _ => "When its link is called".into(),
    }
}

pub fn describe_github(repo: &str, events: &[String], branch: &str) -> String {
    let mut parts: Vec<String> = Vec::new();
    for event in ["push", "pull_request", "tag"] {
        if !events.iter().any(|e| e == event) {
            continue;
        }
        parts.push(match (event, branch.is_empty()) {
            ("push", false) => format!("a push to {branch}"),
            ("push", true) => "a push".into(),
            ("pull_request", false) => format!("a pull request into {branch}"),
            ("pull_request", true) => "a pull request".into(),
            _ => "a new tag".into(),
        });
    }
    match parts.as_slice() {
        [] => format!("On GitHub events in {repo}"),
        [only] => format!("On {only} in {repo}"),
        [rest @ .., last] => format!("On {} or {last} in {repo}", rest.join(", ")),
    }
}

pub fn describe_when(routine: &Routine, zone: &str) -> String {
    if routine.triggers.is_empty() {
        return "Only when run by hand".into();
    }
    let own = if routine.timezone.is_empty() { zone.to_string() } else { routine.timezone.clone() };
    let words: Vec<String> = routine.triggers.iter().map(|t| describe_trigger(t, if t.kind == "once" { zone } else { &own })).collect();
    let text = words.iter().enumerate().map(|(i, w)| if i == 0 { w.clone() } else { lower_first(w) }).collect::<Vec<_>>().join(", and ");
    let timed = routine.triggers.iter().any(|t| t.kind == "cron" && describe_cron(&t.cron).contains(" at "));
    if timed && own != zone { format!("{text} ({})", short_zone(&own)) } else { text }
}

fn place_str(place: &Option<serde_json::Value>, key: &str) -> String {
    place.as_ref().and_then(|p| p.get(key)).and_then(|v| v.as_str()).unwrap_or_default().to_string()
}

pub fn describe_where(routine: &Routine) -> String {
    if routine.action == "message" {
        return match &routine.session {
            Some(session) if !session.title.trim().is_empty() => format!("messages \u{201c}{}\u{201d} in {}", session.title.trim(), session.sandbox_name),
            Some(session) => format!("messages a session in {}", session.sandbox_name),
            None => "messages a deleted session".into(),
        };
    }
    if routine.place.is_none() {
        return "in a new session".into();
    }
    let mut name = routine.place_name.clone();
    if name.is_empty() {
        name = place_str(&routine.place, "sandbox");
    }
    if name.is_empty() {
        name = place_str(&routine.place, "template");
    }
    match place_str(&routine.place, "kind").as_str() {
        "fork" => format!("in a fresh copy of {name}"),
        "template" => format!("in a new sandbox from {name}"),
        _ => format!("in {name}"),
    }
}

pub fn run_status_label(status: &str) -> String {
    match status {
        "queued" => "Queued",
        "starting" => "Starting",
        "delivering" => "Delivering",
        "running" => "Running",
        "succeeded" => "Succeeded",
        "failed" => "Failed",
        "skipped" => "Skipped",
        "missed" => "Missed",
        "cancelled" => "Cancelled",
        "expired" => "Expired",
        other => return upper_first(other),
    }
    .into()
}

fn run_color(status: &str, theme: &Theme) -> Hsla {
    match status {
        "succeeded" => theme.success,
        "failed" => theme.danger,
        "missed" | "expired" => theme.warning,
        "queued" | "starting" | "delivering" | "running" => theme.link,
        _ => theme.faint,
    }
}

fn run_text_color(status: &str, theme: &Theme) -> Hsla {
    match status {
        "failed" => theme.danger,
        "missed" | "expired" => theme.warning,
        "skipped" | "cancelled" => theme.muted,
        _ => theme.text,
    }
}

fn finished_badly(run: Option<&Run>) -> bool {
    run.is_some_and(|r| r.retry_at.is_none() && matches!(r.status.as_str(), "failed" | "missed" | "expired"))
}

pub fn needs_attention(routine: &Routine) -> bool {
    routine.status != "suggested" && (finished_badly(routine.last_run.as_ref()) || (routine.status == "paused" && !routine.status_reason.is_empty()))
}

fn status_rank(routine: &Routine) -> u8 {
    match routine.status.as_str() {
        "active" | "suggested" => 0,
        "paused" => 1,
        _ => 2,
    }
}

fn is_trigger_reminder(routine: &Routine) -> bool {
    !routine.triggers.is_empty() && routine.triggers.iter().all(|t| t.kind == "once")
}

fn is_finished(routine: &Routine) -> bool {
    routine.status == "done" || routine.status == "expired"
}

fn reminder_time(routine: &Routine) -> i64 {
    routine
        .next_fire_at
        .clone()
        .or_else(|| routine.triggers.iter().find_map(|t| t.at.clone()))
        .or_else(|| routine.last_run.as_ref().map(|r| r.created_at.clone()))
        .and_then(|at| crate::time::parse_rfc3339(&at))
        .unwrap_or(0)
}

fn pill(status: &str, theme: &Theme) -> impl IntoElement {
    div()
        .flex_none()
        .flex()
        .items_center()
        .gap_1p5()
        .text_size(px(12.))
        .text_color(run_text_color(status, theme))
        .child(div().flex_none().size(px(6.)).rounded_full().bg(run_color(status, theme)))
        .child(run_status_label(status))
}

fn next_run(routine: &Routine, zone: &str, theme: &Theme) -> gpui::Div {
    let faint = |text: &str| div().text_color(theme.faint).child(text.to_string());
    match routine.status.as_str() {
        "done" => return faint("Done"),
        "expired" => return faint("Ended"),
        "active" => {}
        _ => return faint("—"),
    }
    if let Some(at) = &routine.next_fire_at {
        return div().text_color(theme.text).child(format!("Next {}", parts::format_when(at, zone)));
    }
    if routine.triggers.iter().any(|t| t.kind == "github") {
        return div().text_color(theme.text).child("Runs on GitHub events");
    }
    if routine.triggers.iter().any(|t| t.kind == "webhook") {
        return div().text_color(theme.text).child("Runs when called");
    }
    if !routine.triggers.is_empty() && routine.triggers.iter().all(|t| t.kind == "once" && t.last_fire_at.is_some()) {
        return faint("No more runs");
    }
    faint("Run by hand")
}

fn last_run(routine: &Routine, theme: &Theme) -> gpui::Div {
    let Some(run) = &routine.last_run else { return div().text_color(theme.faint).child("Never run") };
    let at = run.finished_at.clone().or_else(|| run.started_at.clone()).or_else(|| run.scheduled_for.clone()).unwrap_or_else(|| run.created_at.clone());
    div().flex().items_center().gap_1p5().child(pill(&run.status, theme)).child(div().text_color(theme.faint).child(parts::time_ago(&at)))
}

fn menu_item(id: impl Into<gpui::ElementId>, icon: Icon, label: &'static str, danger: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
    let color = if danger { theme.danger } else { theme.text };
    div()
        .id(id.into())
        .px_2p5()
        .h(px(30.))
        .flex()
        .items_center()
        .gap_2()
        .rounded(px(6.))
        .text_size(px(13.))
        .text_color(color)
        .cursor_pointer()
        .hover(|s| s.bg(theme.hover))
        .child(ui::icon(icon, 14., color))
        .child(label)
}

fn menu(theme: &Theme) -> gpui::Div {
    div().absolute().top(px(34.)).right_0().w(px(220.)).p_1().rounded(px(10.)).border_1().border_color(theme.border_strong).bg(theme.elevated).shadow_lg().flex().flex_col()
}

impl Workspace {
    pub fn load_routine_health(&mut self, cx: &mut Context<Self>) {
        let task = parts::request(&self.store, cx, |c| c.get::<Health>("/api/v1/routines/health"));
        cx.spawn(async move |this, cx| {
            if let Ok(health) = task.await {
                this.update(cx, |this, cx| {
                    this.routine_ui.health = Some(health);
                    cx.notify();
                })
                .ok();
            }
        })
        .detach();
    }

    pub fn upsert_routine(&mut self, routine: Routine, cx: &mut Context<Self>) {
        if self.routine_ui.id == routine.id {
            self.routine_ui.fetched = Some(routine.clone());
        }
        self.store.update(cx, |store, cx| {
            match store.routines.iter_mut().find(|r| r.id == routine.id) {
                Some(existing) => {
                    let last = existing.last_run.clone();
                    *existing = routine;
                    if existing.last_run.is_none() {
                        existing.last_run = last;
                    }
                }
                None => store.routines.push(routine),
            }
            cx.notify();
        });
    }

    fn set_routine_status(&mut self, routine: Routine, active: bool, cx: &mut Context<Self>) {
        let label = routine_label(&routine);
        let id = routine.id.clone();
        self.routine_ui.busy.insert(id.clone());
        let path = format!("/api/v1/routines/{}", api::escape(&id));
        let status = if active { "active" } else { "paused" };
        let flips = matches!(routine.status.as_str(), "active" | "paused");
        let original = routine.clone();
        if flips {
            self.upsert_routine(Routine { status: status.into(), ..routine }, cx);
        }
        let task = parts::request(&self.store, cx, move |c| c.patch::<Routine>(&path, json!({ "status": status })));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.routine_ui.busy.remove(&id);
                this.routine_ui.toggling = false;
                match result {
                    Ok(updated) => {
                        let failures = [format!("Could not pause {label}"), format!("Could not resume {label}")];
                        this.store.update(cx, |store, cx| store.dismiss_error_toasts(&failures, cx));
                        this.upsert_routine(updated, cx)
                    }
                    Err(error) => {
                        if flips {
                            this.upsert_routine(original, cx);
                        }
                        this.store.update(cx, |store, cx| store.toast(format!("Could not {} {label}", if active { "resume" } else { "pause" }), Some(error.message), true, cx))
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn run_routine_now(&mut self, routine: Routine, cx: &mut Context<Self>) {
        let label = routine_label(&routine);
        let id = routine.id.clone();
        self.routine_ui.busy.insert(id.clone());
        let path = format!("/api/v1/routines/{}/run", api::escape(&id));
        let task = parts::request(&self.store, cx, move |c| c.post::<Run>(&path, json!({})));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.routine_ui.busy.remove(&id);
                this.routine_ui.running = false;
                match result {
                    Ok(run) => {
                        let skipped = run.status == "skipped";
                        let reason = if run.reason.is_empty() { "a run is still going".to_string() } else { run.reason.clone() };
                        let seen_in_runs = if this.routine_ui.id == run.routine_id { this.routine_ui.runs.iter().find(|r| r.id == run.id).cloned() } else { None };
                        let seen = seen_in_runs.clone().or_else(|| {
                            this.store.read(cx).routines.iter().find(|r| r.id == run.routine_id).and_then(|r| r.last_run.clone()).filter(|last| last.id == run.id)
                        });
                        if this.routine_ui.id == run.routine_id && seen_in_runs.is_none() {
                            this.routine_ui.runs.insert(0, run.clone());
                        }
                        this.store.update(cx, |store, cx| {
                            store.apply_run_answer(run.clone());
                            if skipped {
                                store.toast(format!("Skipped: {reason}"), None, false, cx);
                            } else if let Some(failed) = seen.filter(|s| s.status == "failed") {
                                store.toast(format!("Could not run {label}"), Some(upper_first(&failed.reason)).filter(|r| !r.is_empty()), true, cx);
                            } else {
                                store.toast(format!("Started {label}"), None, false, cx);
                            }
                        });
                    }
                    Err(error) => this.store.update(cx, |store, cx| store.toast(format!("Could not run {label}"), Some(error.message), true, cx)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn automation(&mut self, action: &'static str, cx: &mut Context<Self>) {
        self.routine_ui.automation_busy = true;
        self.routine_ui.list_more_open = false;
        let path = format!("/api/v1/automation/{action}");
        let task = parts::request(&self.store, cx, move |c| c.post::<serde_json::Value>(&path, json!({})));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.routine_ui.automation_busy = false;
                this.store.update(cx, |store, cx| match result {
                    Ok(_) => {
                        let (title, detail) = match action {
                            "pause" => ("All routines paused", "Runs that come due are recorded as skipped until you resume."),
                            "resume" => ("Routines resumed", "Routines run again from their next time."),
                            _ => ("Every routine run stopped", "Runs were cancelled and their turns interrupted. Your own sessions were left alone."),
                        };
                        store.toast(title, Some(detail.into()), false, cx);
                        store.load_routines(cx);
                    }
                    Err(error) => store.toast("Could not change routines", Some(error.message), true, cx),
                });
                this.load_routine_health(cx);
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn ask_stop_everything(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.routine_ui.list_more_open = false;
        self.confirm(
            "Stop every routine run?",
            "All routines are paused, every turn a routine started is interrupted, waiting routine messages are cancelled, and sandboxes that runs created are stopped. Sessions you started yourself are left alone.",
            "Stop every run",
            true,
            |this, _, cx| this.automation("stop", cx),
            window,
            cx,
        );
    }

    fn dismiss_suggestion(&mut self, routine: Routine, cx: &mut Context<Self>) {
        let id = routine.id.clone();
        self.routine_ui.busy.insert(id.clone());
        let path = format!("/api/v1/routines/{}", api::escape(&id));
        let task = parts::request(&self.store, cx, move |c| c.delete(&path));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.routine_ui.busy.remove(&id);
                match result {
                    Ok(()) => this.store.update(cx, |store, cx| {
                        store.routines.retain(|r| r.id != id);
                        cx.notify();
                    }),
                    Err(error) => this.store.update(cx, |store, cx| store.toast(format!("Could not dismiss {}", routine_label(&routine)), Some(error.message), true, cx)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn open_routine_route(&mut self, id: String, window: &mut Window, cx: &mut Context<Self>) {
        self.navigate(Route::Routine(id), window, cx);
    }

    fn routine_row(&mut self, routine: &Routine, index: usize, reminder: bool, zone: &str, me: &str, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let label = routine_label(routine);
        let finished = is_finished(routine);
        let enabled = routine.status == "active";
        let busy = self.routine_ui.busy.contains(&routine.id);
        let active_run = routine.last_run.as_ref().is_some_and(|r| r.active());
        let (open_id, run_routine, toggle_routine) = (routine.id.clone(), routine.clone(), routine.clone());
        let sub = format!("{} · {}", describe_when(routine, zone), lower_first(&describe_where(routine)));
        div()
            .id(SharedString::from(format!("routine-row-{}", routine.id)))
            .px_4()
            .py_3()
            .flex()
            .items_center()
            .gap_4()
            .when(index > 0, |d| d.border_t_1().border_color(theme.border))
            .cursor_pointer()
            .hover(|s| s.bg(theme.hover))
            .on_click(cx.listener(move |this, _, window, cx| this.open_routine_route(open_id.clone(), window, cx)))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .when(!enabled, |d| d.opacity(0.75))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(div().truncate().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(label))
                            .when(routine.status == "paused", |d| d.child(parts::badge("Paused", theme.muted, theme)))
                            .when(needs_attention(routine), |d| d.child(parts::badge("Needs a look", theme.warning, theme)))
                            .when(!routine.owner.is_empty() && routine.owner != me, |d| d.child(div().flex().items_center().gap_1().text_size(px(12.)).text_color(theme.faint).child(ui::icon(Icon::User, 11., theme.faint)).child(routine.owner.clone()))),
                    )
                    .child(div().truncate().text_size(px(12.)).text_color(theme.muted).child(sub)),
            )
            .child(div().flex_none().w(px(170.)).flex().flex_col().items_end().gap_1().text_size(px(12.)).child(next_run(routine, zone, theme)).when(!(reminder && routine.last_run.is_none()), |d| d.child(last_run(routine, theme))))
            .child(
                div()
                    .flex_none()
                    .w(px(130.))
                    .flex()
                    .items_center()
                    .justify_end()
                    .gap_2()
                    .when(!finished && !reminder, |d| {
                        d.child(button(("routine-run-now", index), "Run now").icon(Icon::Play).small().ghost().disabled(busy || active_run).on_click(cx.listener(move |this, _, _, cx| this.run_routine_now(run_routine.clone(), cx))))
                    })
                    .when(!finished, |d| {
                        d.child(parts::switch(("routine-switch", index), enabled, false, theme).on_click(cx.listener(move |this, _, _, cx| {
                            cx.stop_propagation();
                            if !this.routine_ui.busy.contains(&toggle_routine.id) {
                                this.set_routine_status(toggle_routine.clone(), !enabled, cx);
                            }
                        })))
                    }),
            )
            .into_any_element()
    }

    pub fn render_routines(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let loaded = store.routines_loaded || !store.routines.is_empty();
        let me = store.me.as_ref().map(|m| m.login.clone()).unwrap_or_default();
        let mut all = store.routines.clone();
        let zone = self.user_zone(cx);
        all.sort_by(|a, b| status_rank(a).cmp(&status_rank(b)).then_with(|| routine_label(a).to_lowercase().cmp(&routine_label(b).to_lowercase())));
        let suggested: Vec<Routine> = all.iter().filter(|r| r.status == "suggested").cloned().collect();
        let listed: Vec<Routine> = all.iter().filter(|r| r.status != "suggested").cloned().collect();
        let running = listed.iter().filter(|r| r.last_run.as_ref().is_some_and(|run| run.active())).count();
        let health = self.routine_ui.health.clone();
        let paused = health.as_ref().is_some_and(|h| h.automation_paused);
        let trouble = health.as_ref().and_then(|h| {
            if !h.running {
                Some("The scheduler is stopped, so no routine runs until it is back.".to_string())
            } else if !h.stuck.is_empty() {
                Some(format!("{} stuck and did not fire on time.", if h.stuck.len() == 1 { "One trigger is".to_string() } else { format!("{} triggers are", h.stuck.len()) }))
            } else if h.lag_seconds > 300. {
                Some("The scheduler is running late, so runs may start a few minutes after their time.".to_string())
            } else {
                None
            }
        });
        let busy = self.routine_ui.automation_busy;
        let more_open = self.routine_ui.list_more_open;
        let more = div()
            .relative()
            .child(
                ui::icon_button("routines-more", Icon::More, &theme)
                    .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("More routine actions")).into())
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.routine_ui.list_more_open = !this.routine_ui.list_more_open && !this.routine_ui.just_closed();
                        cx.notify();
                    })),
            )
            .when(more_open, |d| {
                d.child(gpui::deferred(
                    menu(&theme)
                        .on_mouse_down_out(cx.listener(|this, _, _, cx| {
                            this.routine_ui.list_more_open = false;
                            this.routine_ui.menu_closed = Some(std::time::Instant::now());
                            cx.notify();
                        }))
                        .child(if paused {
                            menu_item("routines-resume-all", Icon::Play, "Resume all routines", false, &theme).on_click(cx.listener(move |this, _, _, cx| if !busy { this.automation("resume", cx) }))
                        } else {
                            menu_item("routines-pause-all", Icon::Pause, "Pause all routines", false, &theme).on_click(cx.listener(move |this, _, _, cx| if !busy { this.automation("pause", cx) }))
                        })
                        .child(menu_item("routines-stop-all", Icon::Stop, "Stop every run now", true, &theme).on_click(cx.listener(|this, _, window, cx| this.ask_stop_everything(window, cx)))),
                ).with_priority(1))
            });
        let header = div()
            .flex()
            .items_end()
            .gap_3()
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(div().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child("Routines"))
                    .child(div().text_size(px(13.)).text_color(theme.muted).child("Things Claude does on its own: on a schedule, on a GitHub push, or when a link is called.")),
            )
            .child(more)
            .child(button("routines-new", "New routine").icon(Icon::Plus).primary().on_click(cx.listener(|this, _, window, cx| this.open_routine_form(None, false, window, cx))));
        let mut body = div().w_full().max_w(px(860.)).mx_auto().px_8().pt(px(crate::workspace::TOOLBAR_HEIGHT)).pb_10().flex().flex_col().gap_5().child(header);
        if paused {
            body = body.child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .child(div().flex_1().child(parts::callout(Icon::Pause, "All routines are paused. Each run that comes due is recorded as skipped until you resume.", theme.warning, &theme)))
                    .child(button("routines-resume", "Resume").icon(Icon::Play).small().disabled(busy).on_click(cx.listener(|this, _, _, cx| this.automation("resume", cx)))),
            );
        }
        if let Some(trouble) = trouble.filter(|_| !paused) {
            body = body.child(parts::callout(Icon::Alert, trouble, theme.warning, &theme));
        }
        if running > 0 {
            body = body.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_size(px(13.))
                    .text_color(theme.text)
                    .child(ui::dot(theme.success))
                    .child(if running == 1 { "1 routine run in progress".to_string() } else { format!("{running} routine runs in progress") })
                    .child(button("routines-stop-running", "Stop").icon(Icon::Stop).small().ghost().disabled(busy).on_click(cx.listener(|this, _, window, cx| this.ask_stop_everything(window, cx)))),
            );
        }
        if !suggested.is_empty() {
            let mut card = ui::grouped(&theme);
            for (i, routine) in suggested.iter().enumerate() {
                let item_busy = self.routine_ui.busy.contains(&routine.id);
                let (dismiss, add, open) = (routine.clone(), routine.clone(), routine.id.clone());
                card = card.child(
                    div()
                        .id(("suggested-row", i))
                        .px_4()
                        .py_3()
                        .flex()
                        .items_center()
                        .gap_3()
                        .when(i > 0, |d| d.border_t_1().border_color(theme.border))
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.hover))
                        .on_click(cx.listener(move |this, _, window, cx| this.open_routine_route(open.clone(), window, cx)))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .flex()
                                .flex_col()
                                .gap_0p5()
                                .child(div().flex().items_center().gap_2().child(div().text_size(px(13.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(routine_label(routine))).child(parts::badge("Suggested by Claude", theme.link, &theme)))
                                .child(div().truncate().text_size(px(12.)).text_color(theme.muted).child(format!("{} · {}", describe_when(routine, &zone), describe_where(routine)))),
                        )
                        .child(button(("suggested-dismiss", i), "Dismiss").small().disabled(item_busy).on_click(cx.listener(move |this, _, _, cx| this.dismiss_suggestion(dismiss.clone(), cx))))
                        .child(button(("suggested-add", i), "Add").icon(Icon::Plus).small().primary().disabled(item_busy).on_click(cx.listener(move |this, _, _, cx| {
                            let label = routine_label(&add);
                            this.set_routine_status(add.clone(), true, cx);
                            this.store.update(cx, |store, cx| store.toast(format!("Added {label}"), Some("It runs on its schedule from now on.".into()), false, cx));
                        }))),
                );
            }
            body = body.child(card);
        }
        if listed.is_empty() && suggested.is_empty() {
            body = body.child(
                ui::grouped(&theme)
                    .p_8()
                    .items_center()
                    .gap_2()
                    .child(ui::icon(Icon::Repeat, 24., theme.faint))
                    .child(div().text_size(px(15.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(if loaded { "No routines yet" } else { "Loading…" }))
                    .when(loaded, |d| {
                        d.child(div().max_w(px(440.)).text_center().text_size(px(13.)).text_color(theme.muted).child("A routine gives Claude something to do on a schedule, once at a set time, or each time a link is called."))
                            .child(div().pt_2().child(button("routines-empty-new", "New routine").icon(Icon::Plus).primary().on_click(cx.listener(|this, _, window, cx| this.open_routine_form(None, false, window, cx)))))
                            .child(parts::hint("You can also just tell Claude in any session, like \u{201c}every weekday at 9, check CI and tell me what broke\u{201d}.", &theme))
                    }),
            );
        } else {
            let reminders: Vec<Routine> = listed.iter().filter(|r| is_trigger_reminder(r)).cloned().collect();
            let recurring: Vec<Routine> = listed.iter().filter(|r| !is_trigger_reminder(r)).cloned().collect();
            let mut upcoming: Vec<Routine> = reminders.iter().filter(|r| !is_finished(r)).cloned().collect();
            upcoming.sort_by(|a, b| status_rank(a).cmp(&status_rank(b)).then(reminder_time(a).cmp(&reminder_time(b))));
            let mut finished: Vec<Routine> = reminders.iter().filter(|r| is_finished(r)).cloned().collect();
            finished.sort_by_key(|r| std::cmp::Reverse(reminder_time(r)));
            let titled = !upcoming.is_empty() && !recurring.is_empty();
            for (key, label, list) in [("routines", "Routines".to_string(), recurring), ("reminders", "Reminders".to_string(), upcoming)] {
                if list.is_empty() {
                    continue;
                }
                let mut card = ui::grouped(&theme);
                for (i, routine) in list.iter().enumerate() {
                    card = card.child(self.routine_row(routine, i + if key == "reminders" { 10_000 } else { 0 }, key != "routines", &zone, &me, &theme, cx));
                }
                body = body.child(div().flex().flex_col().gap_2p5().when(titled, |d| d.child(ui::group_title(label, cx))).child(card));
            }
            if !finished.is_empty() {
                let open = self.routine_ui.finished_open;
                let label = if finished.len() == 1 { "1 finished reminder".to_string() } else { format!("{} finished reminders", finished.len()) };
                let mut group = div().flex().flex_col().gap_2p5().child(
                    div()
                        .id("finished-reminders")
                        .flex()
                        .items_center()
                        .gap_1()
                        .cursor_pointer()
                        .child(ui::icon(if open { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.muted))
                        .child(ui::group_title(label, cx))
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.routine_ui.finished_open = !this.routine_ui.finished_open;
                            cx.notify();
                        })),
                );
                if open {
                    let mut card = ui::grouped(&theme);
                    for (i, routine) in finished.iter().enumerate() {
                        card = card.child(self.routine_row(routine, i + 20_000, true, &zone, &me, &theme, cx));
                    }
                    group = group.child(card);
                }
                body = body.child(group);
            }
        }
        if !listed.is_empty() || !suggested.is_empty() {
            body = body.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .text_size(px(12.))
                    .text_color(theme.faint)
                    .child(
                        div()
                            .flex()
                            .gap_1()
                            .child(format!("Times are in {}.", parts::zone_label(&zone)))
                            .child(div().id("routines-zone-change").text_color(theme.link).cursor_pointer().child("Change").on_click(cx.listener(|this, _, _, cx| this.store.update(cx, |store, cx| store.open_dashboard("/settings#timezone", cx))))),
                    )
                    .child("You can also just tell Claude in any session, like \u{201c}every weekday at 9, check CI and tell me what broke\u{201d}."),
            );
        }
        div().id("routines").size_full().overflow_y_scroll().bg(theme.page).child(body)
    }

    pub fn open_routine_page(&mut self, id: String, cx: &mut Context<Self>) {
        if self.routine_ui.id != id {
            self.routine_ui = RoutineUi { id: id.clone(), health: self.routine_ui.health.clone(), ..Default::default() };
        }
        self.routine_ui.more_open = false;
        if !self.store.read(cx).routines.iter().any(|r| r.id == id) {
            let path = format!("/api/v1/routines/{}", api::escape(&id));
            let task = parts::request(&self.store, cx, move |c| c.get::<Routine>(&path));
            let wanted = id.clone();
            cx.spawn(async move |this, cx| {
                let result = task.await;
                this.update(cx, |this, cx| {
                    if this.routine_ui.id == wanted {
                        if let Ok(routine) = result {
                            this.routine_ui.fetched = Some(routine);
                        }
                        cx.notify();
                    }
                })
                .ok();
            })
            .detach();
        }
        self.load_runs(cx);
        let id_for_poll = id.clone();
        self.routine_ui.poll = Some(cx.spawn(async move |this, cx| {
            loop {
                let wait = this
                    .update(cx, |this, _| {
                        if this.route != Route::Routine(id_for_poll.clone()) {
                            return None;
                        }
                        Some(if this.routine_ui.runs.iter().any(|r| r.active()) { 10 } else { 60 })
                    })
                    .ok()
                    .flatten();
                let Some(wait) = wait else { return };
                cx.background_executor().timer(Duration::from_secs(wait)).await;
                let still = this
                    .update(cx, |this, cx| {
                        if this.route != Route::Routine(id_for_poll.clone()) {
                            return false;
                        }
                        this.load_runs(cx);
                        true
                    })
                    .unwrap_or(false);
                if !still {
                    return;
                }
            }
        }));
        let id_for_tick = id.clone();
        self.routine_ui.tick = Some(cx.spawn(async move |this, cx| {
            loop {
                cx.background_executor().timer(Duration::from_secs(1)).await;
                let still = this
                    .update(cx, |this, cx| {
                        if this.route != Route::Routine(id_for_tick.clone()) {
                            return false;
                        }
                        if this.routine_ui.runs.iter().any(|r| r.active() && r.started_at.is_some()) {
                            cx.notify();
                        }
                        true
                    })
                    .unwrap_or(false);
                if !still {
                    return;
                }
            }
        }));
    }

    fn load_runs(&mut self, cx: &mut Context<Self>) {
        let id = self.routine_ui.id.clone();
        let path = format!("/api/v1/routines/{}/runs?limit=50", api::escape(&id));
        let task = parts::request(&self.store, cx, move |c| c.get::<Option<Vec<Run>>>(&path));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if this.routine_ui.id != id {
                    return;
                }
                if let Ok(runs) = result {
                    let mut runs = runs.unwrap_or_default();
                    runs.sort_by_key(|r| std::cmp::Reverse(crate::time::parse_rfc3339(r.scheduled_for.as_deref().unwrap_or(&r.created_at)).unwrap_or(0)));
                    this.routine_ui.runs = runs;
                }
                this.routine_ui.runs_loaded = true;
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn current_routine(&self, id: &str, cx: &gpui::App) -> Option<Routine> {
        self.store.read(cx).routines.iter().find(|r| r.id == id).cloned().or_else(|| self.routine_ui.fetched.clone().filter(|r| r.id == id))
    }

    fn run_action(&mut self, run: Run, action: &'static str, cx: &mut Context<Self>) {
        self.routine_ui.busy.insert(run.id.clone());
        let path = format!("/api/v1/runs/{}/{action}", api::escape(&run.id));
        let task = parts::request(&self.store, cx, move |c| c.post::<Option<Run>>(&path, json!({})));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.routine_ui.busy.remove(&run.id);
                match result {
                    Ok(Some(updated)) => {
                        this.routine_ui.runs.retain(|r| r.id != updated.id);
                        this.routine_ui.runs.insert(0, updated);
                        this.load_runs(cx);
                    }
                    Ok(None) => this.load_runs(cx),
                    Err(error) => this.store.update(cx, |store, cx| store.toast(if action == "cancel" { "Could not cancel the run" } else { "Could not run it again" }, Some(error.message), true, cx)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn delete_routine(&mut self, routine: Routine, window: &mut Window, cx: &mut Context<Self>) {
        self.routine_ui.more_open = false;
        let label = routine_label(&routine);
        let suggested = routine.status == "suggested";
        self.confirm(
            if suggested { format!("Dismiss {label}?") } else { format!("Delete {label}?") },
            if suggested { "The suggestion is removed and never runs." } else { "The routine stops and its run history is deleted. Sessions and sandboxes from earlier runs are kept." },
            if suggested { "Dismiss" } else { "Delete routine" },
            true,
            move |this, _, cx| {
                let id = routine.id.clone();
                let path = format!("/api/v1/routines/{}", api::escape(&id));
                let task = parts::request(&this.store, cx, move |c| c.delete(&path));
                cx.spawn(async move |this, cx| {
                    let result = task.await;
                    this.update(cx, |this, cx| {
                        match result {
                            Ok(()) => {
                                this.store.update(cx, |store, cx| {
                                    store.routines.retain(|r| r.id != id);
                                    store.toast(format!("{label} was deleted"), None, false, cx);
                                });
                                if this.route == Route::Routine(id.clone()) {
                                    this.route = Route::Routines;
                                }
                            }
                            Err(error) => this.store.update(cx, |store, cx| store.toast(format!("Could not delete {label}"), Some(error.message), true, cx)),
                        }
                        cx.notify();
                    })
                    .ok();
                })
                .detach();
            },
            window,
            cx,
        );
    }

    fn rotate_webhook(&mut self, routine: Routine, window: &mut Window, cx: &mut Context<Self>) {
        let Some(trigger) = routine.triggers.iter().find(|t| t.kind == "webhook").cloned() else { return };
        self.confirm(
            "Make a new link?",
            "The current link stops working right away. Update the ENT_ROUTINE_URL secret wherever you use it.",
            "Make a new link",
            false,
            move |this, _, cx| {
                let path = format!("/api/v1/routines/{}/triggers/{}/rotate", api::escape(&routine.id), api::escape(&trigger.id));
                let task = parts::request(&this.store, cx, move |c| c.post::<Trigger>(&path, json!({})));
                cx.spawn(async move |this, cx| {
                    let result = task.await;
                    this.update(cx, |this, cx| {
                        match result {
                            Ok(trigger) => {
                                if let Some(url) = trigger.url {
                                    this.routine_ui.revealed.insert(trigger.id.clone(), url);
                                    this.routine_ui.webhook_open = true;
                                }
                                this.store.update(cx, |store, cx| store.toast("New link made", Some("The old link no longer works.".into()), false, cx));
                            }
                            Err(error) => this.store.update(cx, |store, cx| store.toast("Could not make a new link", Some(error.message), true, cx)),
                        }
                        cx.notify();
                    })
                    .ok();
                })
                .detach();
            },
            window,
            cx,
        );
    }

    fn set_signing(&mut self, routine: &Routine, trigger: &Trigger, require: bool, cx: &mut Context<Self>) {
        if self.routine_ui.signing_pending {
            return;
        }
        self.routine_ui.signing_pending = true;
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(std::time::Duration::from_millis(300)).await;
            this.update(cx, |this, cx| {
                if this.routine_ui.signing_pending {
                    this.routine_ui.signing = true;
                    cx.notify();
                }
            })
            .ok();
        })
        .detach();
        let path = format!("/api/v1/routines/{}/triggers/{}/signing", api::escape(&routine.id), api::escape(&trigger.id));
        let task = parts::request(&self.store, cx, move |c| {
            if require { c.send::<Trigger>(ureq::http::Method::PUT, &path, Some(json!({}))) } else { c.send::<Trigger>(ureq::http::Method::DELETE, &path, None) }
        });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.routine_ui.signing = false;
                this.routine_ui.signing_pending = false;
                match result {
                    Ok(trigger) => {
                        this.routine_ui.signed = Some(trigger.signed);
                        this.routine_ui.secret = trigger.secret;
                    }
                    Err(error) => this.store.update(cx, |store, cx| store.toast("Could not change signing", Some(error.message), true, cx)),
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        cx.notify();
    }

    fn webhook_card(&mut self, routine: &Routine, trigger: &Trigger, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let open = self.routine_ui.webhook_open;
        let url = self.routine_ui.revealed.get(&trigger.id).cloned();
        let signed = self.routine_ui.signed.unwrap_or(trigger.signed);
        let copied = self.sandbox_ui.copied.clone().unwrap_or_default();
        let mut card = ui::grouped(theme).child(
            div()
                .id("webhook-head")
                .px_4()
                .py_3()
                .flex()
                .items_center()
                .gap_2()
                .cursor_pointer()
                .on_click(cx.listener(|this, _, _, cx| {
                    this.routine_ui.webhook_open = !this.routine_ui.webhook_open;
                    cx.notify();
                }))
                .child(ui::icon(if open { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.muted))
                .child(div().flex_1().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("Call it from GitHub Actions or a script"))
                .child(parts::hint(if trigger.last_fire_at.is_some() { "Its link has been called" } else { "Not called yet" }, theme)),
        );
        if !open {
            return card.into_any_element();
        }
        let mut body = div().p_4().flex().flex_col().gap_3().border_t_1().border_color(theme.border);
        match &url {
            Some(url) => {
                body = body
                    .child(parts::callout(Icon::Key, "This link is shown only now. Store it as the repository secret ENT_ROUTINE_URL. Making a new link stops the old one.", theme.warning, theme))
                    .child(self.copy_block("webhook-url", url.clone(), &copied, cx))
                    .child(div().flex().flex_col().gap_1p5().child(parts::label("Try it with curl", theme)).child(self.copy_block("webhook-curl", format!("curl -fsS -X POST \\\n  -H 'Content-Type: application/json' \\\n  -H \"Idempotency-Key: $(uuidgen)\" \\\n  --data '{{\"sha\": \"abc123\", \"ref\": \"refs/heads/main\"}}' \\\n  '{url}'"), &copied, cx)).child(parts::hint("The same Idempotency-Key never starts two runs, so retries are safe. What you send is passed to Claude as untrusted data.", theme)));
            }
            None => {
                let routine = routine.clone();
                body = body.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .child(div().flex_1().text_size(px(12.5)).text_color(theme.muted).child("The link is hidden. It is shown only when it is made."))
                        .child(button("webhook-rotate", "Make a new link").icon(Icon::Key).small().on_click(cx.listener(move |this, _, window, cx| this.rotate_webhook(routine.clone(), window, cx)))),
                );
            }
        }
        if let Some(secret) = self.routine_ui.secret.clone() {
            body = body
                .child(parts::callout(Icon::Key, "This secret is shown only now. Store it as the repository secret ENT_ROUTINE_SECRET. Calls without a matching X-Hub-Signature-256 header are refused.", theme.warning, theme))
                .child(self.copy_block("webhook-secret", secret, &copied, cx));
        }
        let (stop_routine, stop_trigger, req_routine, req_trigger) = (routine.clone(), trigger.clone(), routine.clone(), trigger.clone());
        let signing = self.routine_ui.signing;
        body = body.child(
            div()
                .flex()
                .items_center()
                .gap_2()
                .child(div().flex_1().text_size(px(12.5)).text_color(theme.muted).child(if signed {
                    "Calls must be signed with the webhook secret, as GitHub signs its webhooks (X-Hub-Signature-256)."
                } else {
                    "Anyone with the link can call it. Require a signature so a leaked link alone is not enough."
                }))
                .when(signed, |d| d.child(button("webhook-unsign", "Stop requiring").small().ghost().disabled(signing).on_click(cx.listener(move |this, _, _, cx| this.set_signing(&stop_routine, &stop_trigger, false, cx)))))
                .child(button("webhook-sign", if signed { "Make a new secret" } else { "Require a signature" }).icon(Icon::Key).small().disabled(signing).on_click(cx.listener(move |this, _, _, cx| this.set_signing(&req_routine, &req_trigger, true, cx)))),
        );
        let secrets = format!("gh secret set ENT_ROUTINE_URL\n{}gh secret set ENT_TOKEN", if signed { "gh secret set ENT_ROUTINE_SECRET\n" } else { "" });
        let origin = self.store.read(cx).server.trim_end_matches('/').to_string();
        body = body
            .child(div().flex().flex_col().gap_1p5().child(parts::label(format!("1. Store the link{} and an ent API token as repository secrets", if signed { ", its secret" } else { "" }), theme)).child(self.copy_block("webhook-secrets", secrets, &copied, cx)).child(parts::hint("Make the token under Settings › API tokens. The workflow uses it only to read the run’s status, so a Read-only token is enough.", theme)))
            .child(div().flex().flex_col().gap_1p5().child(parts::label("2. Commit a GitHub Actions workflow", theme)).child(self.copy_block("webhook-workflow", github_workflow(&origin, &routine.name, signed), &copied, cx)).child(parts::hint("Runs the routine on every push, then waits for Claude and fails the check if the run fails.", theme)));
        card = card.child(body);
        card.into_any_element()
    }

    pub fn render_routine(&mut self, id: &str, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        if self.routine_ui.id != id {
            self.open_routine_page(id.to_string(), cx);
        }
        let Some(routine) = self.current_routine(id, cx) else {
            let loaded = self.store.read(cx).routines_loaded;
            return div().id("routine-missing").size_full().bg(theme.page).child(ui::empty_state(if loaded { "Routine not found" } else { "Loading…" }, if loaded { "It may have been deleted." } else { "" }, None, cx)).into_any_element();
        };
        let _ = window;
        let zone = self.user_zone(cx);
        let label = routine_label(&routine);
        let finished = is_finished(&routine);
        let suggested = routine.status == "suggested";
        let toggling = self.routine_ui.toggling || self.routine_ui.busy.contains(&routine.id);
        let running = self.routine_ui.running;
        let mut sub = format!("{} · {}", describe_when(&routine, &zone), describe_where(&routine));
        if routine.status == "active" {
            if let Some(next) = &routine.next_fire_at {
                let far = crate::time::parse_rfc3339(next).is_some_and(|at| at - crate::time::now() > 7 * 86_400);
                let when = if far { parts::format_when(next, &zone) } else { parts::time_until(next) };
                sub.push_str(&format!(" · next {when}"));
            }
        }
        let more_open = self.routine_ui.more_open;
        let (toggle_routine, run_routine, add_routine, dup_routine, edit_routine, del_routine) = (routine.clone(), routine.clone(), routine.clone(), routine.clone(), routine.clone(), routine.clone());
        let enabled = routine.status == "active";
        let mut actions = div().flex().items_center().gap_2();
        if suggested {
            actions = actions.child(button("routine-add", "Add routine").icon(Icon::Plus).primary().disabled(toggling).on_click(cx.listener(move |this, _, _, cx| {
                this.routine_ui.toggling = true;
                this.set_routine_status(add_routine.clone(), true, cx);
            })));
        } else if !finished {
            actions = actions.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(parts::switch("routine-active", enabled, false, &theme).on_click(cx.listener(move |this, _, _, cx| {
                        if this.routine_ui.toggling {
                            return;
                        }
                        this.routine_ui.toggling = true;
                        this.set_routine_status(toggle_routine.clone(), !enabled, cx);
                    })))
                    .child(div().text_size(px(13.)).text_color(theme.text).child(if enabled { "Active" } else { "Paused" })),
            );
        }
        actions = actions
            .child(button("routine-run", "Run now").icon(Icon::Play).disabled(running || suggested).on_click(cx.listener(move |this, _, _, cx| {
                this.routine_ui.running = true;
                this.run_routine_now(run_routine.clone(), cx);
            })))
            .child(
                div()
                    .relative()
                    .child(ui::icon_button("routine-more", Icon::More, &theme).tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("More actions")).into()).on_click(cx.listener(|this, _, _, cx| {
                        this.routine_ui.more_open = !this.routine_ui.more_open && !this.routine_ui.just_closed();
                        cx.notify();
                    })))
                    .when(more_open, |d| {
                        d.child(gpui::deferred(
                            menu(&theme)
                                .on_mouse_down_out(cx.listener(|this, _, _, cx| {
                                    this.routine_ui.more_open = false;
                                    this.routine_ui.menu_closed = Some(std::time::Instant::now());
                                    cx.notify();
                                }))
                                .child(menu_item("routine-edit", Icon::Pencil, "Edit", false, &theme).on_click(cx.listener(move |this, _, window, cx| {
                                    this.routine_ui.more_open = false;
                                    this.open_routine_form(Some(edit_routine.clone()), false, window, cx);
                                })))
                                .child(menu_item("routine-duplicate", Icon::Copy, "Duplicate", false, &theme).on_click(cx.listener(move |this, _, window, cx| {
                                    this.routine_ui.more_open = false;
                                    this.open_routine_form(Some(dup_routine.clone()), true, window, cx);
                                })))
                                .child(menu_item("routine-delete", Icon::Trash, if suggested { "Dismiss" } else { "Delete" }, true, &theme).on_click(cx.listener(move |this, _, window, cx| this.delete_routine(del_routine.clone(), window, cx)))),
                        ).with_priority(1))
                    }),
            );
        let header = div()
            .flex()
            .flex_col()
            .gap_4()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_1()
                    .text_size(px(12.5))
                    .text_color(theme.muted)
                    .child(div().id("crumb-routines").cursor_pointer().hover(|s| s.text_color(theme.text)).child("Routines").on_click(cx.listener(|this, _, window, cx| this.navigate(Route::Routines, window, cx))))
                    .child(ui::icon(Icon::ChevronRight, 13., theme.faint))
                    .child(div().truncate().text_color(theme.text).child(label.clone())),
            )
            .child(
                div()
                    .flex()
                    .items_start()
                    .gap_4()
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .gap_1()
                            .child(
                                div()
                                    .flex()
                                    .items_center()
                                    .gap_2()
                                    .child(div().truncate().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child(label.clone()))
                                    .when(suggested, |d| d.child(parts::badge("Suggested by Claude", theme.link, &theme)))
                                    .when(finished, |d| d.child(parts::badge(if routine.status == "done" { "Done" } else { "Ended" }, theme.muted, &theme))),
                            )
                            .child(div().text_size(px(12.5)).text_color(theme.muted).child(sub))
                            .when(routine.status == "paused" && !routine.status_reason.is_empty(), |d| d.child(div().text_size(px(12.5)).text_color(theme.warning).child(format!("Paused: {}", routine.status_reason)))),
                    )
                    .child(actions),
            );
        let mut settings = div().p_4().flex().flex_col().gap_3();
        let rows: Vec<(&str, String)> = vec![("Name", label.clone()), ("When", describe_when(&routine, &zone)), ("Where", upper_first(&describe_where(&routine)))];
        for (name, value) in rows {
            settings = settings.child(div().flex().gap_4().text_size(px(13.)).child(div().w(px(120.)).flex_none().text_color(theme.muted).child(name)).child(div().flex_1().min_w_0().text_color(theme.text).child(value)));
        }
        settings = settings.child(
            div()
                .flex()
                .flex_col()
                .gap_1p5()
                .child(parts::label("What Claude should do", &theme))
                .child(div().rounded(px(8.)).bg(theme.field).p_3().text_size(px(13.)).line_height(px(19.)).text_color(theme.text).child(routine.prompt.clone())),
        );
        if routine.created_by == "claude" {
            if let Some(origin) = routine.created_in.clone() {
                let route = Route::Session(origin.sandbox_id.clone(), origin.claude_id.clone());
                settings = settings.child(
                    div()
                        .flex()
                        .flex_wrap()
                        .text_size(px(12.))
                        .text_color(theme.faint)
                        .child("Made by Claude in\u{a0}")
                        .child(div().id("routine-origin").text_color(theme.link).cursor_pointer().child(if origin.title.trim().is_empty() { "a session".to_string() } else { format!("\u{201c}{}\u{201d}", origin.title.trim()) }).on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx))))
                        .when_some(routine.expires_at.clone(), |d, at| d.child(format!(". Ends {}", parts::format_when(&at, &zone))))
                        .child("."),
                );
            }
        }
        let edit_routine = routine.clone();
        let settings_card = ui::grouped(&theme)
            .child(parts::card_header("Settings", Some(button("routine-edit-button", "Edit").icon(Icon::Pencil).small().on_click(cx.listener(move |this, _, window, cx| this.open_routine_form(Some(edit_routine.clone()), false, window, cx))).into_any_element()), &theme))
            .child(settings);
        let webhook = routine.triggers.iter().find(|t| t.kind == "webhook").cloned();
        let webhook_card = webhook.map(|trigger| self.webhook_card(&routine, &trigger, &theme, cx));
        let runs = self.routine_ui.runs.clone();
        let shown: Vec<(Run, usize)> = fold_skipped_runs(&runs).into_iter().take(20).collect();
        let shown_count: usize = shown.iter().map(|(_, also)| 1 + also).sum();
        let count_hint = match runs.len() {
            0 => None,
            n if n > shown_count => Some(format!("last {shown_count} runs")),
            1 => Some("1 run".to_string()),
            n => Some(format!("{n} runs")),
        };
        let own_sandbox = if routine.action == "start" && place_str(&routine.place, "kind") == "sandbox" { routine.place_name.clone() } else { routine.session.as_ref().map(|s| s.sandbox_name.clone()).unwrap_or_default() };
        let mut history = ui::grouped(&theme).child(parts::card_header("Run history", count_hint.map(|h| parts::hint(h, &theme).into_any_element()), &theme));
        if runs.is_empty() {
            history = history.child(div().p_4().text_size(px(13.)).text_color(theme.muted).child(if !self.routine_ui.runs_loaded { "Loading…" } else if suggested { "Nothing runs until you add it." } else { "No runs yet. Run now tries it once." }));
        }
        for (i, (run, also_skipped)) in shown.iter().enumerate() {
            history = history.child(self.run_row(run, *also_skipped, i, &zone, &own_sandbox, &theme, cx));
        }
        let body = div()
            .w_full()
            .max_w(px(860.))
            .mx_auto()
            .px_8()
            .pt(px(crate::workspace::TOOLBAR_HEIGHT))
            .pb_10()
            .flex()
            .flex_col()
            .gap_5()
            .child(header)
            .child(settings_card)
            .children(webhook_card)
            .child(history);
        div().id("routine").size_full().overflow_y_scroll().bg(theme.page).child(body).into_any_element()
    }

    fn starting_note_due(&mut self, run: &Run, cx: &mut Context<Self>) -> bool {
        if run.status != "starting" {
            self.routine_ui.starting_since.remove(&run.id);
            return true;
        }
        if let Some(since) = self.routine_ui.starting_since.get(&run.id) {
            return since.elapsed() >= STARTING_NOTE_AFTER;
        }
        self.routine_ui.starting_since.insert(run.id.clone(), std::time::Instant::now());
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(STARTING_NOTE_AFTER).await;
            this.update(cx, |_, cx| cx.notify()).ok();
        })
        .detach();
        false
    }

    fn run_row(&mut self, run: &Run, also_skipped: usize, index: usize, zone: &str, own_sandbox: &str, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let at = run.scheduled_for.clone().unwrap_or_else(|| run.created_at.clone());
        let duration = run.started_at.as_deref().and_then(|start| {
            let start = crate::time::parse_rfc3339(start)?;
            let end = run.finished_at.as_deref().and_then(crate::time::parse_rfc3339).unwrap_or_else(crate::time::now);
            Some(parts::format_duration((end - start) as f64))
        });
        let attempt = run.attempt.max(1);
        let tries = run.tries.max(1).max(attempt);
        let note = if run.active() { if self.starting_note_due(run, cx) { upper_first(&run.state_detail) } else { String::new() } } else if !run.summary.is_empty() { parts::plain(&run.summary) } else { upper_first(&run.reason) };
        let busy = self.routine_ui.busy.contains(&run.id);
        let session = run.session.as_ref().filter(|s| !s.claude_id.is_empty()).map(|s| Route::Session(s.sandbox_id.clone(), s.claude_id.clone()));
        let retryable = matches!(run.status.as_str(), "failed" | "missed" | "cancelled" | "expired");
        let (cancel_run, retry_run) = (run.clone(), run.clone());
        let failed_note = run.status == "failed" && run.summary.is_empty();
        let show_sandbox = !run.sandbox_name.is_empty() && run.sandbox_name != own_sandbox && session.is_none();
        div()
            .px_4()
            .py_2p5()
            .flex()
            .flex_col()
            .gap_1()
            .when(index > 0, |d| d.border_t_1().border_color(theme.border))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_size(px(12.5))
                    .child(pill(&run.status, theme))
                    .child(div().text_color(theme.text).child(parts::format_when(&at, zone)))
                    .when_some(duration, |d, duration| d.child(div().text_color(theme.faint).child(format!("· {duration}"))))
                    .when(tries > 1, |d| d.child(parts::badge(format!("Attempt {attempt} of {tries}"), theme.muted, theme)))
                    .when(also_skipped > 0, |d| d.child(parts::badge(format!("{} times", also_skipped + 1), theme.muted, theme)))
                    .when(run.manual, |d| d.child(parts::badge("By hand", theme.muted, theme)))
                    .when(run.outcome == "fail" && run.status == "succeeded", |d| d.child(parts::badge("Reported a problem", theme.danger, theme)))
                    .child(div().flex_1())
                    .when_some(session, |d, route| {
                        d.child(div().id(("run-session", index)).text_color(theme.link).cursor_pointer().child("Open session").on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx))))
                    })
                    .when(run.active(), |d| d.child(button(("run-cancel", index), "Cancel").small().ghost().disabled(busy).on_click(cx.listener(move |this, _, _, cx| this.run_action(cancel_run.clone(), "cancel", cx)))))
                    .when(!run.active() && retryable, |d| {
                        d.child(button(("run-retry", index), if run.retry_at.is_some() { "Retry now" } else { "Run again" }).small().ghost().disabled(busy).on_click(cx.listener(move |this, _, _, cx| this.run_action(retry_run.clone(), "retry", cx))))
                    }),
            )
            .when(!note.is_empty(), |d| d.child(div().text_size(px(12.5)).line_height(px(18.)).text_color(if failed_note { theme.danger } else { theme.muted }).child(note)))
            .when_some(run.retry_at.clone(), |d, retry| d.child(div().text_size(px(12.)).text_color(theme.muted).child(format!("Trying again {} as attempt {} of {}.", parts::format_when(&retry, zone), attempt + 1, tries.max(attempt + 1)))))
            .when(show_sandbox || !run.event.is_empty(), |d| {
                d.child(
                    div()
                        .flex()
                        .items_center()
                        .gap_2()
                        .text_size(px(12.))
                        .text_color(theme.faint)
                        .when(show_sandbox, |d| d.child(div().flex().items_center().gap_1().child(ui::icon(Icon::Sandbox, 12., theme.faint)).child(run.sandbox_name.clone())))
                        .when(!run.event.is_empty(), |d| d.child(div().truncate().font_family(crate::theme::MONO_FONT).child(run.event.clone()))),
                )
            })
            .into_any_element()
    }
}

fn github_workflow(base: &str, name: &str, signed: bool) -> String {
    let origin = if base.is_empty() { "https://your-ent-server".to_string() } else { base.to_string() };
    let fire: Vec<String> = if signed {
        vec![
            "          ROUTINE_SECRET: ${{ secrets.ENT_ROUTINE_SECRET }}".into(),
            "        run: |".into(),
            "          body='{\"sha\": \"${{ github.sha }}\", \"ref\": \"${{ github.ref }}\"}'".into(),
            "          signature=$(printf %s \"$body\" | openssl dgst -sha256 -hmac \"$ROUTINE_SECRET\" -r | cut -d\" \" -f1)".into(),
            "          run=$(curl -fsS -X POST \\".into(),
            "            -H 'Content-Type: application/json' \\".into(),
            "            -H \"Idempotency-Key: ${{ github.run_id }}-${{ github.run_attempt }}\" \\".into(),
            "            -H \"X-Hub-Signature-256: sha256=$signature\" \\".into(),
            "            --data \"$body\" \\".into(),
        ]
    } else {
        vec![
            "        run: |".into(),
            "          run=$(curl -fsS -X POST \\".into(),
            "            -H 'Content-Type: application/json' \\".into(),
            "            -H \"Idempotency-Key: ${{ github.run_id }}-${{ github.run_attempt }}\" \\".into(),
            "            --data '{\"sha\": \"${{ github.sha }}\", \"ref\": \"${{ github.ref }}\"}' \\".into(),
        ]
    };
    let mut lines: Vec<String> = vec![
        format!("name: {name}"),
        "on:".into(),
        "  push:".into(),
        "jobs:".into(),
        "  routine:".into(),
        "    runs-on: ubuntu-latest".into(),
        "    steps:".into(),
        "      - name: Fire the routine".into(),
        "        id: fire".into(),
        "        env:".into(),
        "          ROUTINE_URL: ${{ secrets.ENT_ROUTINE_URL }}".into(),
    ];
    lines.extend(fire);
    lines.extend([
        "            \"$ROUTINE_URL\" | jq -r '.runs[0].id')".to_string(),
        "          echo \"run=$run\" >> \"$GITHUB_OUTPUT\"".into(),
        "      - name: Wait for Claude".into(),
        "        env:".into(),
        "          ENT_TOKEN: ${{ secrets.ENT_TOKEN }}".into(),
        "        run: |".into(),
        "          for attempt in $(seq 1 120); do".into(),
        "            status=$(curl -fsS -H \"Authorization: Bearer $ENT_TOKEN\" \\".into(),
        format!("              \"{origin}/api/v1/runs/${{{{ steps.fire.outputs.run }}}}\" | jq -r .status)"),
        "            echo \"Run is $status\"".into(),
        "            case \"$status\" in".into(),
        "              succeeded|skipped) exit 0 ;;".into(),
        "              failed|missed|cancelled|expired) exit 1 ;;".into(),
        "            esac".into(),
        "            sleep 30".into(),
        "          done".into(),
        "          exit 1".into(),
    ]);
    lines.join("\n")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn folds_a_burst_of_skipped_runs_into_one_row() {
        let run = |id: &str, status: &str, reason: &str| Run { id: id.into(), status: status.into(), reason: reason.into(), ..Default::default() };
        let runs = vec![run("1", "skipped", "busy"), run("2", "skipped", "busy"), run("3", "skipped", "busy"), run("4", "succeeded", ""), run("5", "skipped", "busy"), run("6", "skipped", "paused")];
        let folded: Vec<(String, usize)> = fold_skipped_runs(&runs).into_iter().map(|(r, also)| (r.id, also)).collect();
        assert_eq!(folded, vec![("1".into(), 2), ("4".into(), 0), ("5".into(), 0), ("6".into(), 0)]);
    }

    #[test]
    fn describes_cron_like_the_web() {
        assert_eq!(describe_cron("15 12 * * *"), "Every day at 12:15");
        assert_eq!(describe_cron("0 9 * * 1-5"), "Every weekday at 09:00");
        assert_eq!(describe_cron("*/10 * * * *"), "Every 10 minutes");
        assert_eq!(describe_cron("30 * * * *"), "Every hour at :30");
        assert_eq!(describe_cron("0 8 1 * *"), "Every month on the 1st at 08:00");
        assert_eq!(describe_cron("0 9 * * 1"), "Every Monday at 09:00");
        assert_eq!(describe_every("2h"), "Every 2 hours");
        assert_eq!(describe_every("1d"), "Every day");
    }

    #[test]
    fn names_routines_readably() {
        assert_eq!(human_name("djulkalendern-daily"), "Djulkalendern daily");
        assert_eq!(clip_words("check the deploy notes and the currently deployed commit then report back", 20), "check the deploy…");
    }

    #[test]
    fn describes_github_triggers_like_the_web() {
        let events = |list: &[&str]| list.iter().map(|e| e.to_string()).collect::<Vec<_>>();
        assert_eq!(describe_github("acme/app", &events(&["push"]), "main"), "On a push to main in acme/app");
        assert_eq!(describe_github("acme/app", &events(&["tag", "push", "pull_request"]), ""), "On a push, a pull request or a new tag in acme/app");
        assert_eq!(describe_github("acme/app", &[], ""), "On GitHub events in acme/app");
    }

    #[test]
    fn does_not_say_reminder_twice() {
        let reminder = |prompt: &str| Routine { name: "standup".into(), prompt: prompt.into(), reminder: true, ..Default::default() };
        assert_eq!(routine_label(&reminder("Reminder: standup in ten minutes")), "Reminder: standup in ten minutes");
        assert_eq!(routine_label(&reminder("standup in ten minutes")), "Reminder: standup in ten minutes");
        assert_eq!(routine_label(&reminder("Reminders are fun")), "Reminder: Reminders are fun");
    }
}
