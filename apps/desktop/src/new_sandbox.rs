use gpui::{App, Context, Entity, EventEmitter, FocusHandle, Focusable, FontWeight, SharedString, Subscription, Window, div, prelude::*, px};
use serde_json::json;

use crate::api::{ApiError, Me, Repo, Sandbox, Size, Template, Worker};
use crate::dialogs::{NextChoice, PreviousChoice};
use crate::input::{InputEvent, TextInput};
use crate::store::Store;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon, button};

pub const MIN_CPUS: f64 = 1.;
pub const MAX_CPUS: f64 = 64.;
pub const MIN_MEMORY_MB: f64 = 1024.;
pub const MIN_DISK_GB: f64 = 20.;
const DEFAULT_GROUP: &str = "default";
const GROUP_PREFIX: &str = "group:";
const DEFAULT_SIZE: &str = "medium";
const RESERVED_DISK_GB: f64 = 5.;
const DISK_OVERCOMMIT: f64 = 2.;
const DESKTOP_MEMORY_GB: f64 = 2.;
const CUSTOM: &str = "custom";

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Need {
    pub cpus: f64,
    pub memory_mb: f64,
    pub disk_gb: f64,
}

impl Need {
    fn of(size: &Size) -> Self {
        Self { cpus: size.cpus as f64, memory_mb: size.memory_mb as f64, disk_gb: size.disk_gb as f64 }
    }
}

const MINIMUM: Need = Need { cpus: MIN_CPUS, memory_mb: MIN_MEMORY_MB, disk_gb: MIN_DISK_GB };

pub fn format_memory(mb: f64) -> String {
    if mb == 0. || mb >= 1024. {
        let gb = mb / 1024.;
        if gb.fract() == 0. { format!("{gb:.0} GB") } else { format!("{gb:.1} GB") }
    } else {
        format!("{mb:.0} MB")
    }
}

fn format_free_memory(mb: f64) -> String {
    format!("{:.1} GB", mb.max(0.) / 1024.)
}

fn free_memory_mb(worker: &Worker) -> f64 {
    (worker.info.memory_mb - worker.reserved_memory_mb - worker.alloc_memory_mb).max(0) as f64
}

fn free_disk_gb(worker: &Worker) -> f64 {
    let reserved = if worker.info.reserved_disk_gb > 0 { worker.info.reserved_disk_gb as f64 } else { RESERVED_DISK_GB };
    let usable = worker.stats.disk_free_gb as f64 - reserved;
    if usable <= 0. {
        return 0.;
    }
    usable.min(((usable * 1024. * DISK_OVERCOMMIT - worker.disk_growth_mb as f64) / 1024.).floor()).max(0.)
}

fn most_free_memory_mb(workers: &[&Worker]) -> f64 {
    workers.iter().map(|w| free_memory_mb(w)).fold(0., f64::max)
}

fn most_free_disk_gb(workers: &[&Worker]) -> f64 {
    workers.iter().map(|w| free_disk_gb(w)).fold(0., f64::max)
}

pub fn owned_usage(me: &Me, sandboxes: &[Sandbox]) -> Need {
    let mut usage = Need { cpus: 0., memory_mb: 0., disk_gb: 0. };
    for sandbox in sandboxes.iter().filter(|s| s.owned_by(Some(me)) && s.state != "deleting") {
        usage.disk_gb += sandbox.disk_gb as f64;
        if sandbox.state != "stopped" && sandbox.state != "error" {
            usage.cpus += sandbox.cpus as f64;
            usage.memory_mb += sandbox.memory_mb as f64;
        }
    }
    usage
}

pub fn has_quota(me: &Me) -> bool {
    me.quota.cpus > 0 || me.quota.memory_mb > 0 || me.quota.disk_gb > 0
}

pub fn quota_room(me: Option<&Me>, sandboxes: &[Sandbox]) -> Option<Need> {
    let me = me?;
    if me.admin || !has_quota(me) {
        return None;
    }
    let usage = owned_usage(me, sandboxes);
    let left = |limit: u32, used: f64| if limit > 0 { (limit as f64 - used).max(0.) } else { f64::INFINITY };
    Some(Need { cpus: left(me.quota.cpus, usage.cpus), memory_mb: left(me.quota.memory_mb, usage.memory_mb), disk_gb: left(me.quota.disk_gb, usage.disk_gb) })
}

pub fn quota_problem(size: Need, room: Option<Need>) -> Option<String> {
    let room = room?;
    if size.cpus > room.cpus {
        return Some(format!("Over your limit: {} vCPU left", room.cpus));
    }
    if size.memory_mb > room.memory_mb {
        return Some(format!("Over your limit: {} memory left", format_memory(room.memory_mb)));
    }
    if size.disk_gb > room.disk_gb {
        return Some(format!("Over your limit: {} GB disk left", room.disk_gb));
    }
    None
}

fn disk_short_on<'a>(memory_mb: f64, disk_gb: f64, workers: &[&'a Worker]) -> Option<Vec<&'a Worker>> {
    let roomy: Vec<&Worker> = workers.iter().copied().filter(|w| free_memory_mb(w) >= memory_mb).collect();
    if disk_gb <= 0. || roomy.is_empty() || roomy.iter().any(|w| free_disk_gb(w) >= disk_gb) {
        return None;
    }
    Some(roomy)
}

pub fn fit_problem(memory_mb: f64, workers: &[&Worker], disk_gb: f64) -> Option<String> {
    if workers.is_empty() {
        return None;
    }
    let free = most_free_memory_mb(workers);
    if free < memory_mb {
        let free_disk = most_free_disk_gb(workers);
        if free_disk < disk_gb {
            return Some(format!("Needs {} memory and {disk_gb} GB disk, {} and {free_disk} GB free", format_memory(memory_mb), format_free_memory(free)));
        }
        return Some(format!("Needs {} memory, {} free", format_memory(memory_mb), format_free_memory(free)));
    }
    disk_short_on(memory_mb, disk_gb, workers).map(|short| format!("Needs {disk_gb} GB disk, {} GB free", most_free_disk_gb(&short)))
}

fn disk_room_advice(short: &[&Worker]) -> &'static str {
    if short.iter().any(|w| w.disk_growth_mb > 0) {
        "stop a sandbox you are not using or delete one you no longer need to make room."
    } else {
        "delete a sandbox you no longer need to make room."
    }
}

fn capitalized(text: &str) -> String {
    let mut chars = text.chars();
    chars.next().map(|first| first.to_uppercase().chain(chars).collect()).unwrap_or_default()
}

pub fn smallest_size_problem(workers: &[&Worker]) -> Option<String> {
    fit_problem(MIN_MEMORY_MB, workers, MIN_DISK_GB)
}

fn nothing_fits_advice(workers: &[&Worker]) -> String {
    let free_disk = most_free_disk_gb(workers);
    let advice = if free_disk < MIN_DISK_GB { disk_room_advice(workers) } else { "stop a sandbox you are not using to make room." };
    format!(
        "No sandbox fits right now, of any size ({} memory and {free_disk} GB disk free at most). {}",
        format_free_memory(most_free_memory_mb(workers)),
        capitalized(advice)
    )
}

pub fn fit_advice(memory_mb: f64, workers: &[&Worker], disk_gb: f64, smallest_disk_gb: f64) -> Option<String> {
    fit_problem(memory_mb, workers, disk_gb)?;
    if smallest_size_problem(workers).is_some() {
        return Some(nothing_fits_advice(workers));
    }
    if let Some(short) = disk_short_on(memory_mb, disk_gb, workers) {
        let most = most_free_disk_gb(&short);
        let next = if most >= MIN_DISK_GB.max(smallest_disk_gb) { "Pick a smaller disk, or " } else { "" };
        return Some(format!("There isn’t {disk_gb} GB of disk free right now ({most} GB at most). {}", capitalized(&format!("{next}{}", disk_room_advice(&short)))));
    }
    let free_disk = most_free_disk_gb(workers);
    if free_disk < disk_gb {
        return Some(format!(
            "No worker has {} of memory and {disk_gb} GB of disk free right now ({} and {free_disk} GB at most). {}",
            format_memory(memory_mb),
            format_free_memory(most_free_memory_mb(workers)),
            capitalized(disk_room_advice(workers))
        ));
    }
    Some(format!(
        "No worker has {} of memory free right now ({} at most). Stop a sandbox you are not using to make room.",
        format_memory(memory_mb),
        format_free_memory(most_free_memory_mb(workers))
    ))
}

pub fn member_no_room(smaller_fits: bool, running: bool) -> &'static str {
    match (smaller_fits, running) {
        (true, true) => "There’s no room for a sandbox this size right now. Stop a sandbox you aren’t using, pick a smaller size, or try again in a few minutes.",
        (true, false) => "There’s no room for a sandbox this size right now. Pick a smaller size, or try again in a few minutes.",
        (false, true) => "There’s no room for a new sandbox right now, whatever its size. Stop a sandbox you aren’t using, or try again in a few minutes.",
        (false, false) => "There’s no room for a new sandbox right now. Try again in a few minutes.",
    }
}

fn server_default_size(sizes: &[Size]) -> String {
    if let Some(marked) = sizes.iter().find(|s| s.default) {
        return marked.name.clone();
    }
    if sizes.iter().any(|s| s.name == DEFAULT_SIZE) {
        return DEFAULT_SIZE.into();
    }
    sizes.first().map(|s| s.name.clone()).unwrap_or_else(|| DEFAULT_SIZE.into())
}

pub fn preferred_size(sizes: &[Size], workers: &[&Worker], room: Option<Need>, custom_allowed: bool) -> String {
    let fallback = server_default_size(sizes);
    if workers.is_empty() && room.is_none() {
        return fallback;
    }
    let fitting: Vec<&Size> = sizes
        .iter()
        .filter(|s| quota_problem(Need::of(s), room).is_none() && (workers.is_empty() || fit_problem(s.memory_mb as f64, workers, s.disk_gb as f64).is_none()))
        .collect();
    if fitting.iter().any(|s| s.name == fallback) {
        return fallback;
    }
    if fitting.is_empty() {
        let smallest = sizes.iter().min_by_key(|s| s.memory_mb);
        let custom_fits = quota_problem(MINIMUM, room).is_none() && (workers.is_empty() || fit_problem(MIN_MEMORY_MB, workers, MIN_DISK_GB).is_none());
        if !custom_allowed {
            return smallest.map(|s| s.name.clone()).unwrap_or(fallback);
        }
        return match smallest {
            Some(smallest) if !custom_fits => smallest.name.clone(),
            _ => CUSTOM.into(),
        };
    }
    fitting.iter().fold(fitting[0], |largest, s| if s.memory_mb > largest.memory_mb { s } else { largest }).name.clone()
}

pub fn fitting_custom_size(workers: &[&Worker], room: Option<Need>, wanted: Option<Need>) -> Need {
    let free = (if workers.is_empty() { f64::INFINITY } else { most_free_memory_mb(workers) }).min(room.map(|r| r.memory_mb).unwrap_or(f64::INFINITY));
    let memory_mb = MIN_MEMORY_MB.max(wanted.map(|w| w.memory_mb).unwrap_or(2048.).min((free / 512.).floor() * 512.));
    let Some(wanted) = wanted else {
        return Need { cpus: MIN_CPUS, memory_mb, disk_gb: MIN_DISK_GB };
    };
    let roomy: Vec<&Worker> = workers.iter().copied().filter(|w| free_memory_mb(w) >= memory_mb).collect();
    let free_disk = if roomy.is_empty() { f64::INFINITY } else { most_free_disk_gb(&roomy) };
    Need {
        cpus: MIN_CPUS.max(wanted.cpus.min(room.map(|r| r.cpus).unwrap_or(f64::INFINITY))),
        memory_mb,
        disk_gb: MIN_DISK_GB.max(wanted.disk_gb.min(room.map(|r| r.disk_gb).unwrap_or(f64::INFINITY)).min(free_disk)),
    }
}

pub fn custom_size_problem(size: Need) -> Option<String> {
    if size.cpus.fract() != 0. || size.cpus.is_nan() || size.cpus < MIN_CPUS || size.cpus > MAX_CPUS {
        return Some(format!("vCPUs must be a whole number from {MIN_CPUS} to {MAX_CPUS}."));
    }
    if !size.memory_mb.is_finite() || size.memory_mb < MIN_MEMORY_MB {
        return Some("Memory must be at least 1 GB.".into());
    }
    if size.disk_gb.fract() != 0. || size.disk_gb.is_nan() || size.disk_gb < MIN_DISK_GB {
        return Some(format!("Disk must be a whole number of at least {MIN_DISK_GB} GB."));
    }
    None
}

pub fn closest_fixed_size(template: &Template, sizes: &[Size]) -> Option<String> {
    let roomy = sizes.iter().filter(|s| s.cpus >= template.cpus && s.memory_mb >= template.memory_mb && s.disk_gb >= template.disk_gb);
    if let Some(least) = roomy.min_by_key(|s| s.memory_mb) {
        return Some(least.name.clone());
    }
    sizes.iter().find(|s| s.name == template.size).or_else(|| sizes.iter().max_by_key(|s| s.memory_mb)).map(|s| s.name.clone())
}

pub fn largest_fixed_size_within(sizes: &[Size], limit: Need) -> Option<String> {
    sizes
        .iter()
        .filter(|s| s.cpus as f64 <= limit.cpus && s.memory_mb as f64 <= limit.memory_mb && s.disk_gb as f64 <= limit.disk_gb)
        .max_by_key(|s| s.memory_mb)
        .map(|s| s.name.clone())
}

fn size_blurb(name: &str) -> &'static str {
    match name {
        "small" => "Scripts and quick fixes",
        "medium" => "Most agent sessions",
        "large" => "Big builds and test suites",
        "xlarge" => "The heaviest builds and many agents at once",
        _ => "",
    }
}

fn size_hint(size: &Size) -> String {
    [size.price.as_str(), size_blurb(&size.name)].into_iter().filter(|s| !s.is_empty()).collect::<Vec<_>>().join(" · ")
}

pub fn capitalize(value: &str) -> String {
    let mut chars = value.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().chain(chars).collect(),
        None => String::new(),
    }
}

fn version_label(version: u32) -> String {
    if version > 0 { format!("v{version}") } else { "—".into() }
}

fn number_text(value: f64) -> String {
    if value.fract() == 0. { format!("{value:.0}") } else { format!("{value}") }
}

fn repo_name(value: &str) -> Option<String> {
    let trimmed = value.trim();
    let trimmed = trimmed.strip_prefix("https://github.com/").or_else(|| trimmed.strip_prefix("http://github.com/")).unwrap_or(trimmed);
    let trimmed = trimmed.strip_suffix(".git").unwrap_or(trimmed);
    let (owner, name) = trimmed.split_once('/')?;
    let valid = |part: &str| !part.is_empty() && part.chars().all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '.' | '-'));
    (valid(owner) && valid(name)).then(|| trimmed.to_string())
}

pub enum NewSandboxEvent {
    Created(Sandbox),
    Dismiss,
}

#[derive(Clone, Copy, PartialEq)]
enum Field {
    Name,
    Cpus,
    Memory,
    Disk,
    Repo,
}

pub struct NewSandboxDialog {
    store: Entity<Store>,
    sizes: Vec<Size>,
    workers: Vec<Worker>,
    room: Option<Need>,
    member: Option<bool>,
    github_installed: bool,
    templates: Option<Vec<Template>>,
    from: String,
    size: String,
    size_chosen: bool,
    placement: String,
    name: Entity<TextInput>,
    cpus: Entity<TextInput>,
    memory: Entity<TextInput>,
    disk: Entity<TextInput>,
    repo_query: Entity<TextInput>,
    repos: Vec<String>,
    repo_list: Option<Vec<Repo>>,
    repo_error: Option<String>,
    active_repo: Option<usize>,
    pending: bool,
    error: Option<String>,
    error_link: Option<crate::api::ServerLink>,
    clean: bool,
    custom_allowed: bool,
    opened_at: std::time::Instant,
    _subscriptions: Vec<Subscription>,
}

impl EventEmitter<NewSandboxEvent> for NewSandboxDialog {}

impl NewSandboxDialog {
    pub fn saving(&self) -> bool {
        self.pending
    }

    pub fn new(store: Entity<Store>, initial_from: Option<String>, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let (sizes, room, member, github_installed, templates, custom_allowed) = {
            let s = store.read(cx);
            let templates = s.templates_loaded.then(|| usable_templates(&s.templates));
            let member = s.me.as_ref().filter(|me| !me.admin).map(|_| s.sandboxes.iter().any(|sb| sb.state == "running" || sb.state == "starting"));
            (s.sizes.clone(), quota_room(s.me.as_ref(), &s.sandboxes), member, s.integrations.as_ref().is_some_and(|i| i.github.installed), templates, !s.fixed_sizes)
        };
        let name = cx.new(|cx| TextInput::new(cx, "optional, like mossy-oak"));
        let cpus = cx.new(|cx| TextInput::new(cx, "1"));
        let memory = cx.new(|cx| TextInput::new(cx, "2"));
        let disk = cx.new(|cx| TextInput::new(cx, "20"));
        let repo_query = cx.new(|cx| TextInput::new(cx, if github_installed { "Search repositories or type owner/name" } else { "owner/name, then press Enter" }));
        let mut subscriptions = Vec::new();
        for (input, field) in [(&name, Field::Name), (&cpus, Field::Cpus), (&memory, Field::Memory), (&disk, Field::Disk), (&repo_query, Field::Repo)] {
            subscriptions.push(cx.subscribe_in(input, window, move |this: &mut Self, _, event, window, cx| this.input_event(field, event, window, cx)));
        }
        name.read(cx).focus_handle(cx).focus(window, cx);
        let mut dialog = Self {
            store,
            sizes,
            workers: Vec::new(),
            room,
            member,
            github_installed,
            templates,
            custom_allowed,
            opened_at: std::time::Instant::now(),
            from: String::new(),
            size: String::new(),
            size_chosen: false,
            placement: String::new(),
            name,
            cpus,
            memory,
            disk,
            repo_query,
            repos: Vec::new(),
            repo_list: None,
            repo_error: None,
            active_repo: None,
            pending: false,
            error: None,
            error_link: None,
            clean: false,
            _subscriptions: subscriptions,
        };
        dialog.size = preferred_size(&dialog.sizes, &dialog.target_workers(), dialog.room, dialog.custom_allowed);
        if dialog.size == CUSTOM {
            let fit = fitting_custom_size(&dialog.target_workers(), dialog.room, None);
            dialog.set_custom(fit, cx);
        }
        dialog.load(initial_from, cx);
        dialog
    }

    fn load(&mut self, initial_from: Option<String>, cx: &mut Context<Self>) {
        let workers = self.store.update(cx, |store, cx| store.call(cx, |c| c.get::<Vec<Worker>>("/api/v1/nodes")));
        cx.spawn(async move |this, cx| {
            let Ok(workers) = workers.await else { return };
            this.update(cx, |this, cx| {
                this.workers = workers;
                if !this.size_chosen && this.from.is_empty() {
                    this.size = preferred_size(&this.sizes, &this.target_workers(), this.room, this.custom_allowed);
                    if this.size == CUSTOM {
                        let fit = fitting_custom_size(&this.target_workers(), this.room, None);
                        this.set_custom(fit, cx);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        let templates = self.store.update(cx, |store, cx| store.call(cx, |c| c.get::<Vec<Template>>("/api/v1/templates")));
        cx.spawn(async move |this, cx| {
            let templates = templates.await.map(|t| usable_templates(&t)).unwrap_or_default();
            this.update(cx, |this, cx| {
                this.templates = Some(templates);
                if let Some(initial) = initial_from.filter(|_| this.from.is_empty()) {
                    if this.templates.as_ref().is_some_and(|t| t.iter().any(|t| t.name == initial)) {
                        this.start_from(initial, cx);
                    }
                }
                cx.notify();
            })
            .ok();
        })
        .detach();
        if self.github_installed {
            let repos = self.store.update(cx, |store, cx| store.call(cx, |c| c.get::<Vec<Repo>>("/api/v1/github/repos")));
            cx.spawn(async move |this, cx| {
                let result = repos.await;
                this.update(cx, |this, cx| {
                    match result {
                        Ok(list) => this.repo_list = Some(list),
                        Err(error) => this.repo_error = Some(crate::api::failure_message("Could not load your repositories", &error)),
                    }
                    cx.notify();
                })
                .ok();
            })
            .detach();
        }
    }

    fn input_event(&mut self, field: Field, event: &InputEvent, window: &mut Window, cx: &mut Context<Self>) {
        match event {
            InputEvent::Cancel if !self.pending => cx.emit(NewSandboxEvent::Dismiss),
            InputEvent::Changed => {
                if field == Field::Name {
                    self.name.update(cx, |input, cx| input.name_in_place(cx));
                }
                if field == Field::Repo {
                    self.active_repo = None;
                }
                cx.notify();
            }
            InputEvent::Up | InputEvent::Down if field == Field::Repo => {
                let count = self.visible_repos(cx).len();
                if count == 0 {
                    return;
                }
                let down = matches!(event, InputEvent::Down);
                self.active_repo = Some(match (self.active_repo, down) {
                    (None, true) => 0,
                    (None, false) => count - 1,
                    (Some(i), true) => (i + 1).min(count - 1),
                    (Some(i), false) => i.saturating_sub(1),
                });
                cx.notify();
            }
            InputEvent::Submit if field == Field::Repo => self.repo_enter(cx),
            InputEvent::Submit if self.opened_at.elapsed() >= std::time::Duration::from_millis(500) => self.submit(cx),
            InputEvent::Submit => {}
            _ => {}
        }
        let _ = window;
    }

    fn fields(&self) -> Vec<Field> {
        let mut fields = vec![Field::Name];
        if self.size == CUSTOM {
            fields.extend([Field::Cpus, Field::Memory, Field::Disk]);
        }
        if self.from.is_empty() {
            fields.push(Field::Repo);
        }
        fields
    }

    fn input(&self, field: Field) -> &Entity<TextInput> {
        match field {
            Field::Name => &self.name,
            Field::Cpus => &self.cpus,
            Field::Memory => &self.memory,
            Field::Disk => &self.disk,
            Field::Repo => &self.repo_query,
        }
    }

    fn move_focus(&mut self, delta: isize, window: &mut Window, cx: &mut Context<Self>) {
        let fields = self.fields();
        let current = fields.iter().position(|f| self.input(*f).read(cx).focus_handle(cx).is_focused(window)).unwrap_or(0) as isize;
        let next = fields[(current + delta).rem_euclid(fields.len() as isize) as usize];
        self.input(next).read(cx).focus_handle(cx).focus(window, cx);
    }

    fn set_custom(&mut self, size: Need, cx: &mut Context<Self>) {
        self.cpus.update(cx, |input, cx| input.set_text(number_text(size.cpus), cx));
        self.memory.update(cx, |input, cx| input.set_text(number_text(size.memory_mb / 1024.), cx));
        self.disk.update(cx, |input, cx| input.set_text(number_text(size.disk_gb), cx));
    }

    fn custom_size(&self, cx: &App) -> Need {
        let read = |input: &Entity<TextInput>| input.read(cx).text().trim().parse::<f64>().unwrap_or(f64::NAN);
        Need { cpus: read(&self.cpus), memory_mb: (read(&self.memory) * 1024.).round(), disk_gb: read(&self.disk) }
    }

    fn chosen_size(&self, cx: &App) -> Need {
        if self.size == CUSTOM {
            return self.custom_size(cx);
        }
        self.sizes.iter().find(|s| s.name == self.size).map(Need::of).unwrap_or(Need { cpus: 0., memory_mb: 0., disk_gb: 0. })
    }

    fn chosen_template(&self) -> Option<&Template> {
        if self.from.is_empty() {
            return None;
        }
        self.templates.as_ref()?.iter().find(|t| t.name == self.from)
    }

    fn chosen_group(&self) -> &str {
        self.placement.strip_prefix(GROUP_PREFIX).unwrap_or("")
    }

    fn chosen_node(&self) -> &str {
        if self.placement.starts_with(GROUP_PREFIX) { "" } else { &self.placement }
    }

    fn template_group(&self, template: &Template) -> String {
        self.workers.iter().find(|w| w.id == template.node_id).map(|w| w.group.clone()).unwrap_or_else(|| DEFAULT_GROUP.into())
    }

    fn target_workers(&self) -> Vec<&Worker> {
        let schedulable = self.workers.iter().filter(|w| w.schedulable);
        if let Some(template) = self.chosen_template() {
            let group = self.template_group(template);
            return schedulable.filter(|w| w.group == group).collect();
        }
        let node = self.chosen_node();
        if !node.is_empty() {
            return schedulable.filter(|w| w.name == node).collect();
        }
        let group = if self.chosen_group().is_empty() { DEFAULT_GROUP } else { self.chosen_group() };
        schedulable.filter(|w| w.group == group).collect()
    }

    fn worker_groups(&self) -> Vec<String> {
        let mut groups: Vec<String> = Vec::new();
        for worker in &self.workers {
            if !groups.contains(&worker.group) {
                groups.push(worker.group.clone());
            }
        }
        groups.sort_by(|a, b| match (a == DEFAULT_GROUP, b == DEFAULT_GROUP) {
            (true, false) => std::cmp::Ordering::Less,
            (false, true) => std::cmp::Ordering::Greater,
            _ => a.cmp(b),
        });
        groups
    }

    fn size_problem(&self, cx: &App) -> Option<String> {
        if self.size == CUSTOM {
            if let Some(invalid) = custom_size_problem(self.custom_size(cx)) {
                return Some(invalid);
            }
        }
        let chosen = self.chosen_size(cx);
        if let Some(quota) = quota_problem(chosen, self.room) {
            return Some(quota);
        }
        let advice = fit_advice(chosen.memory_mb, &self.target_workers(), chosen.disk_gb, self.chosen_template().map(|t| t.disk_gb as f64).unwrap_or(MIN_DISK_GB))?;
        let Some(running) = self.member else { return Some(advice) };
        let smaller_fits = self.sizes.iter().any(|option| (option.memory_mb as f64) < chosen.memory_mb && self.unfit_problem(Need::of(option)).is_none());
        Some(member_no_room(smaller_fits, running).into())
    }

    fn unfit_problem(&self, size: Need) -> Option<String> {
        quota_problem(size, self.room).or_else(|| self.room_problem(size.memory_mb, size.disk_gb))
    }

    fn room_problem(&self, memory_mb: f64, disk_gb: f64) -> Option<String> {
        let problem = fit_problem(memory_mb, &self.target_workers(), disk_gb)?;
        Some(if self.member.is_some() { "No room right now".into() } else { problem })
    }

    fn pick_size(&mut self, name: String, cx: &mut Context<Self>) {
        self.size = name;
        self.size_chosen = true;
        cx.notify();
    }

    fn start_custom(&mut self, cx: &mut Context<Self>) {
        let base = self.chosen_size(cx);
        if self.size != CUSTOM && base.cpus > 0. {
            let custom = if self.unfit_problem(base).is_some() { fitting_custom_size(&self.target_workers(), self.room, Some(base)) } else { base };
            self.set_custom(custom, cx);
        }
        self.size = CUSTOM.into();
        self.size_chosen = true;
        cx.notify();
    }

    fn start_from(&mut self, name: String, cx: &mut Context<Self>) {
        self.from = name;
        if let Some(template) = self.chosen_template().cloned() {
            let named = self.sizes.iter().find(|s| s.name == template.size && s.cpus == template.cpus && s.memory_mb == template.memory_mb && s.disk_gb == template.disk_gb);
            let closest = if self.custom_allowed { None } else { closest_fixed_size(&template, &self.sizes) };
            match (named, closest) {
                (Some(size), _) => self.size = size.name.clone(),
                (None, Some(closest)) => self.size = closest,
                (None, None) => {
                    self.size = CUSTOM.into();
                    let custom = Need {
                        cpus: if template.cpus > 0 { template.cpus as f64 } else { 1. },
                        memory_mb: if template.memory_mb > 0 { template.memory_mb as f64 } else { 2048. },
                        disk_gb: if template.disk_gb > 0 { template.disk_gb as f64 } else { 20. },
                    };
                    self.set_custom(custom, cx);
                }
            }
        } else {
            self.size = preferred_size(&self.sizes, &self.target_workers(), self.room, self.custom_allowed);
            if self.size == CUSTOM {
                let fit = fitting_custom_size(&self.target_workers(), self.room, None);
                self.set_custom(fit, cx);
            }
        }
        cx.notify();
    }

    fn visible_repos(&self, cx: &App) -> Vec<Repo> {
        let query = self.repo_query.read(cx).text().trim().to_lowercase();
        self.repo_list.as_deref().unwrap_or_default().iter().filter(|r| query.is_empty() || r.full_name.to_lowercase().contains(&query)).take(100).cloned().collect()
    }

    fn toggle_repo(&mut self, full_name: &str, cx: &mut Context<Self>) {
        if let Some(i) = self.repos.iter().position(|r| r == full_name) {
            self.repos.remove(i);
        } else {
            self.repos.push(full_name.to_string());
        }
        cx.notify();
    }

    fn add_typed_repo(&mut self, cx: &mut Context<Self>) -> bool {
        let Some(name) = repo_name(self.repo_query.read(cx).text()) else { return false };
        if !self.repos.contains(&name) {
            self.repos.push(name);
        }
        self.repo_query.update(cx, |input, cx| input.set_text("", cx));
        true
    }

    fn repo_enter(&mut self, cx: &mut Context<Self>) {
        let visible = self.visible_repos(cx);
        if let Some(repo) = self.active_repo.and_then(|i| visible.get(i)) {
            let name = repo.full_name.clone();
            self.toggle_repo(&name, cx);
            return;
        }
        if visible.len() == 1 {
            let name = visible[0].full_name.clone();
            self.toggle_repo(&name, cx);
            self.repo_query.update(cx, |input, cx| input.set_text("", cx));
            return;
        }
        self.add_typed_repo(cx);
        cx.notify();
    }

    fn submit(&mut self, cx: &mut Context<Self>) {
        if self.pending {
            return;
        }
        self.error_link = None;
        let template = self.chosen_template().cloned();
        if template.is_none() && !self.repo_query.read(cx).text().trim().is_empty() && !self.add_typed_repo(cx) {
            if self.visible_repos(cx).is_empty() {
                self.error = Some("Repositories must look like owner/name.".into());
                cx.notify();
                return;
            }
            self.repo_query.update(cx, |input, cx| input.set_text("", cx));
        }
        let typed_name = self.name.read(cx).text().trim().to_string();
        if let Some(problem) = crate::dialogs::invalid_name_message(&typed_name).filter(|_| !typed_name.is_empty()) {
            self.error = Some(problem.into());
            cx.notify();
            return;
        }
        if let Some(problem) = self.size_problem(cx) {
            self.error = Some(problem);
            cx.notify();
            return;
        }
        self.error = None;
        self.pending = true;
        cx.notify();
        let chosen = self.chosen_size(cx);
        let mut body = serde_json::Map::new();
        let name = self.name.read(cx).text().trim().to_string();
        if !name.is_empty() {
            body.insert("name".into(), json!(name));
        }
        if self.size == CUSTOM {
            body.insert("cpus".into(), json!(chosen.cpus as u32));
            body.insert("memoryMB".into(), json!(chosen.memory_mb as u32));
            body.insert("diskGB".into(), json!(chosen.disk_gb as u32));
        } else {
            body.insert("size".into(), json!(self.size));
        }
        if let Some(template) = &template {
            body.insert("from".into(), json!(template.name));
        } else {
            if !self.chosen_node().is_empty() {
                body.insert("node".into(), json!(self.chosen_node()));
            }
            if !self.chosen_group().is_empty() {
                body.insert("group".into(), json!(self.chosen_group()));
            }
            if !self.repos.is_empty() {
                body.insert("repos".into(), json!(self.repos));
            }
            if self.clean {
                body.insert("clean".into(), json!(true));
            }
        }
        let dialog = cx.entity().downgrade();
        let failed_dialog = dialog.clone();
        self.store.update(cx, |store, cx| {
            store.create_sandbox_with(
                serde_json::Value::Object(body),
                cx,
                move |store, sandbox, cx| {
                    let worker = if sandbox.node_name.is_empty() { "a worker".to_string() } else { sandbox.node_name.clone() };
                    store.toast(format!("Creating {}", sandbox.name), Some(format!("Scheduled on {worker}. It boots in a few seconds.")), false, cx);
                    cx.defer(move |cx| {
                        dialog.update(cx, |_, cx| cx.emit(NewSandboxEvent::Created(sandbox))).ok();
                    });
                },
                move |_, error, cx| {
                    cx.defer(move |cx| {
                        failed_dialog.update(cx, |this, cx| this.failed(error, cx)).ok();
                    });
                },
            )
        });
    }

    fn failed(&mut self, error: ApiError, cx: &mut Context<Self>) {
        self.pending = false;
        let mut message = crate::api::failure_message("Could not create the sandbox", &error);
        if let Some(fits) = &error.fits {
            if self.custom_allowed {
                self.size = CUSTOM.into();
                self.set_custom(Need::of(fits), cx);
                message = format!("{}. The custom size is now the largest that fits.", message.trim_end_matches('.'));
            } else if let Some(fitting) = largest_fixed_size_within(&self.sizes, Need::of(fits)).filter(|name| *name != self.size) {
                message = format!("{}. The size is now {fitting}, the largest that fits.", message.trim_end_matches('.'));
                self.size = fitting;
            }
        }
        self.error = Some(message);
        self.error_link = error.link.clone();
        cx.notify();
    }

    fn label(text: &'static str, theme: &Theme) -> gpui::Div {
        div().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(text)
    }

    fn hint(text: impl Into<SharedString>, theme: &Theme) -> gpui::Div {
        div().text_size(px(11.5)).line_height(px(16.)).text_color(theme.faint).child(text.into())
    }

    fn field(&self, input: &Entity<TextInput>, window: &Window, cx: &App) -> gpui::Div {
        let theme = cx.theme();
        let focused = input.read(cx).focus_handle(cx).is_focused(window);
        div()
            .rounded(px(8.))
            .border_1()
            .border_color(if focused { theme.focus_ring } else { theme.border_strong })
            .bg(theme.app)
            .px_3()
            .py_1p5()
            .text_size(px(13.5))
            .line_height(px(20.))
            .text_color(theme.text)
            .on_mouse_down(gpui::MouseButton::Left, focus_on_click(input))
            .child(input.clone())
    }

    fn render_start_from(&self, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let template = self.chosen_template();
        let hint = match (template, &self.templates) {
            (Some(t), _) => format!(
                "A copy of {} {}{}.{}",
                t.name,
                version_label(t.version),
                if t.setup.is_empty() { "" } else { ", then its setup command runs once after the first boot" },
                if t.clean { " It is clean: none of your credentials reach it." } else { "" }
            ),
            (None, Some(list)) if list.is_empty() => "Save a prepared sandbox as a template to start new ones from it.".into(),
            _ => "Ubuntu 24.04 with Claude Code. Pick a template to start from a prepared disk instead.".into(),
        };
        let mut options: Vec<(String, String)> = vec![(String::new(), "Blank image".into())];
        for t in self.templates.as_deref().unwrap_or_default() {
            options.push((t.name.clone(), format!("Template {} · {}{}", t.name, version_label(t.version), if t.clean { " · clean" } else { "" })));
        }
        let chips = if self.templates.is_none() {
            div().text_size(px(12.5)).text_color(theme.faint).child("Loading templates…")
        } else {
            div().flex().flex_wrap().gap_1p5().children(options.into_iter().enumerate().map(|(i, (value, label))| {
                let selected = value == self.from;
                div()
                    .id(("from", i))
                    .px_2p5()
                    .py_1()
                    .rounded(px(7.))
                    .text_size(px(12.5))
                    .cursor_pointer()
                    .border_1()
                    .border_color(if selected { theme.focus_ring } else { theme.border })
                    .bg(if selected { theme.selected } else { theme.field })
                    .text_color(if selected { theme.text } else { theme.muted })
                    .hover(|s| s.text_color(theme.text))
                    .child(label)
                    .on_click(cx.listener(move |this, _, _, cx| this.start_from(value.clone(), cx)))
            }))
        };
        div().flex().flex_col().gap_1p5().child(Self::label("Start from", &theme)).child(chips).child(Self::hint(hint, &theme))
    }

    fn render_worker(&self, cx: &mut Context<Self>) -> Option<gpui::Div> {
        let theme = *cx.theme();
        let template = self.chosen_template();
        let schedulable: Vec<&Worker> = self.workers.iter().filter(|w| w.schedulable).collect();
        let groups = self.worker_groups();
        if template.is_none() && groups.len() <= 1 && schedulable.len() <= 1 {
            return None;
        }
        if let Some(template) = template {
            let on = if template.node_name.is_empty() { "the template’s worker".to_string() } else { template.node_name.clone() };
            return Some(
                div()
                    .flex()
                    .flex_col()
                    .gap_1p5()
                    .child(Self::label("Worker", &theme))
                    .child(div().h(px(32.)).px_3().flex().items_center().rounded(px(8.)).bg(theme.field).text_size(px(13.)).text_color(theme.faint).child(if template.node_name.is_empty() { "The template’s worker".to_string() } else { template.node_name.clone() }))
                    .child(Self::hint(format!("Runs on {on}, or on another worker in its {} group when that one is full.", self.template_group(template)), &theme)),
            );
        }
        let mut options: Vec<(String, String)> = Vec::new();
        if groups.len() > 1 {
            for group in &groups {
                options.push((if group == DEFAULT_GROUP { String::new() } else { format!("{GROUP_PREFIX}{group}") }, format!("Automatic in {group}")));
            }
        } else {
            options.push((String::new(), "Automatic (best fit)".into()));
        }
        for worker in &schedulable {
            let group = if groups.len() > 1 { format!("{} · ", worker.group) } else { String::new() };
            options.push((worker.name.clone(), format!("{} · {group}{} memory free", worker.name, format_free_memory(free_memory_mb(worker)))));
        }
        let current = options.iter().position(|(value, _)| *value == self.placement).unwrap_or(0);
        let label = options[current].1.clone();
        let next = options[(current + 1) % options.len()].0.clone();
        Some(
            div().flex().flex_col().gap_1p5().child(Self::label("Worker", &theme)).child(
                ui::picker("new-sandbox-worker", Some(Icon::Sandbox), label, "", &theme).h(px(32.)).on_click(cx.listener(move |this, _, _, cx| {
                    this.placement = next.clone();
                    if !this.size_chosen {
                        this.size = preferred_size(&this.sizes, &this.target_workers(), this.room, this.custom_allowed);
                    }
                    cx.notify();
                })),
            ),
        )
    }

    fn size_card(&self, id: usize, title: String, specs: Vec<String>, hint: String, warn: bool, selected: bool, theme: &Theme) -> gpui::Stateful<gpui::Div> {
        div()
            .id(("size-card", id))
            .flex_1()
            .min_w(px(0.))
            .p_2p5()
            .rounded(px(10.))
            .border_1()
            .border_color(if selected { theme.focus_ring } else { theme.border })
            .bg(if selected { theme.selected } else { theme.surface })
            .cursor_pointer()
            .hover(|s| s.border_color(theme.border_strong))
            .flex()
            .flex_col()
            .gap_1()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .child(div().flex_1().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title))
                    .when(selected, |d| d.child(ui::icon(Icon::Check, 13., theme.text))),
            )
            .children(specs.into_iter().map(|s| div().text_size(px(11.5)).text_color(theme.muted).child(s)))
            .child(div().text_size(px(11.)).line_height(px(15.)).text_color(if warn { theme.warning } else { theme.faint }).child(hint))
    }

    fn render_size(&self, window: &Window, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        let mut cards = div().flex().gap_2();
        for (i, option) in self.sizes.iter().enumerate() {
            let unfit = self.unfit_problem(Need::of(option));
            let specs = vec![format!("{} vCPU", option.cpus), format!("{} memory", format_memory(option.memory_mb as f64)), format!("{} GB disk", option.disk_gb)];
            let name = option.name.clone();
            cards = cards.child(
                self.size_card(i, capitalize(&option.name), specs, unfit.clone().unwrap_or_else(|| size_hint(option)), unfit.is_some(), self.size == option.name, &theme)
                    .on_click(cx.listener(move |this, _, _, cx| this.pick_size(name.clone(), cx))),
            );
        }
        if self.custom_allowed {
            let custom_unfit = quota_problem(MINIMUM, self.room).or_else(|| self.room_problem(MIN_MEMORY_MB, MIN_DISK_GB));
            let custom_hint = custom_unfit.clone().unwrap_or_else(|| "From 1 vCPU, 1 GB memory and 20 GB disk".into());
            cards = cards.child(
                self.size_card(self.sizes.len(), "Custom".into(), vec!["Pick vCPU, memory and disk".into()], custom_hint, custom_unfit.is_some(), self.size == CUSTOM, &theme)
                    .on_click(cx.listener(|this, _, _, cx| this.start_custom(cx))),
            );
        }
        let custom = self.custom_size(cx);
        let template_disk = self.chosen_template().map(|t| t.disk_gb).filter(|d| *d > 0);
        div()
            .flex()
            .flex_col()
            .gap_1p5()
            .child(Self::label("Size", &theme))
            .child(cards)
            .when(self.size == CUSTOM, |d| {
                d.child(
                    div()
                        .flex()
                        .gap_2()
                        .child(div().flex_1().flex().flex_col().gap_1().child(Self::hint("vCPUs", &theme)).child(self.field(&self.cpus, window, cx)))
                        .child(div().flex_1().flex().flex_col().gap_1().child(Self::hint("Memory (GB)", &theme)).child(self.field(&self.memory, window, cx)))
                        .child(div().flex_1().flex().flex_col().gap_1().child(Self::hint("Disk (GB)", &theme)).child(self.field(&self.disk, window, cx))),
                )
            })
            .when_some(template_disk, |d, disk| d.child(Self::hint(format!("Defaults to the template’s size. The disk is never smaller than the template’s {disk} GB."), &theme)))
            .when(self.size == CUSTOM && custom.memory_mb > 0. && custom.memory_mb < DESKTOP_MEMORY_GB * 1024., |d| {
                d.child(Self::hint(format!("Claude Code and the desktop browser together need at least {DESKTOP_MEMORY_GB} GB of memory; with less they run out and hang."), &theme))
            })
    }

    fn render_clean(&self, cx: &mut Context<Self>) -> Option<gpui::Div> {
        if self.chosen_template().is_some() {
            return None;
        }
        let theme = *cx.theme();
        let checked = self.clean;
        let check = div()
            .id("new-sandbox-clean")
            .flex()
            .items_center()
            .gap_2()
            .cursor_pointer()
            .text_size(px(13.))
            .text_color(theme.text)
            .on_click(cx.listener(|this, _, _, cx| {
                this.clean = !this.clean;
                cx.notify();
            }))
            .child(
                div()
                    .size(px(14.))
                    .flex_none()
                    .rounded(px(4.))
                    .border_1()
                    .border_color(if checked { theme.accent } else { theme.border_strong })
                    .bg(if checked { theme.accent } else { theme.app })
                    .flex()
                    .items_center()
                    .justify_center()
                    .when(checked, |d| d.child(ui::icon(Icon::Check, 10., theme.accent_text))),
            )
            .child("Clean sandbox");
        Some(
            div()
                .flex()
                .flex_col()
                .gap_1p5()
                .child(check)
                .child(Self::hint("None of your credentials: no Claude sign-in, GitHub access, Settings variables, apps or saved logins. For automated agents. Forks and templates of it stay clean.", &theme)),
        )
    }

    fn render_repos(&self, window: &Window, cx: &mut Context<Self>) -> gpui::Div {
        let theme = *cx.theme();
        if self.chosen_template().is_some() {
            return div()
                .p_3()
                .rounded(px(8.))
                .bg(theme.field)
                .text_size(px(12.5))
                .text_color(theme.muted)
                .child("Repositories, files and environment overrides come from the template, so they are not set here.");
        }
        let query = self.repo_query.read(cx).text().trim().to_string();
        let visible = self.visible_repos(cx);
        let mut list = div().id("repo-list").max_h(px(168.)).overflow_y_scroll().flex().flex_col();
        if let Some(error) = &self.repo_error {
            list = list.child(div().p_2().text_size(px(12.5)).text_color(theme.faint).child(error.clone()));
        } else if self.repo_list.is_none() {
            list = list.child(div().p_2().text_size(px(12.5)).text_color(theme.faint).child("Loading repositories…"));
        } else if visible.is_empty() {
            let empty = if !query.is_empty() && repo_name(&query).is_some() { format!("Press Enter to add {query}") } else { "No matching repositories".into() };
            list = list.child(div().p_2().text_size(px(12.5)).text_color(theme.faint).child(empty));
        } else {
            for (i, repo) in visible.iter().enumerate() {
                let checked = self.repos.contains(&repo.full_name);
                let active = self.active_repo == Some(i);
                let name = repo.full_name.clone();
                list = list.child(
                    div()
                        .id(("repo", i))
                        .px_2()
                        .py_1()
                        .flex()
                        .items_center()
                        .gap_2()
                        .rounded(px(6.))
                        .cursor_pointer()
                        .when(active, |d| d.bg(theme.selected))
                        .hover(|s| s.bg(theme.hover))
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.active_repo = Some(i);
                            this.toggle_repo(&name, cx);
                        }))
                        .child(
                            div()
                                .size(px(14.))
                                .flex_none()
                                .rounded(px(4.))
                                .border_1()
                                .border_color(if checked { theme.accent } else { theme.border_strong })
                                .bg(if checked { theme.accent } else { theme.app })
                                .flex()
                                .items_center()
                                .justify_center()
                                .when(checked, |d| d.child(ui::icon(Icon::Check, 10., theme.accent_text))),
                        )
                        .child(div().flex_none().text_size(px(13.)).text_color(theme.text).child(repo.full_name.clone()))
                        .when(repo.private, |d| d.child(ui::icon(Icon::Lock, 11., theme.faint)))
                        .child(div().flex_1().min_w_0().truncate().text_size(px(11.5)).text_color(theme.faint).child(repo.description.clone())),
                );
            }
        }
        let focused = self.repo_query.read(cx).focus_handle(cx).is_focused(window);
        let picker = div()
            .on_mouse_down(gpui::MouseButton::Left, focus_on_click(&self.repo_query))
            .rounded(px(8.))
            .border_1()
            .border_color(if focused { theme.focus_ring } else { theme.border_strong })
            .bg(theme.app)
            .flex()
            .flex_col()
            .child(
                div()
                    .px_3()
                    .py_1p5()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(ui::icon(Icon::Search, 13., theme.faint))
                    .child(div().flex_1().min_w_0().text_size(px(13.5)).line_height(px(20.)).text_color(theme.text).child(self.repo_query.clone())),
            )
            .when(self.github_installed, |d| d.child(div().border_t_1().border_color(theme.border).p_1().child(list)));
        let store = self.store.clone();
        div()
            .flex()
            .flex_col()
            .gap_1p5()
            .child(
                div()
                    .flex()
                    .items_center()
                    .child(div().flex_1().child(Self::label("Repositories", &theme)))
                    .when(!self.repos.is_empty(), |d| d.child(Self::hint(format!("{} selected", self.repos.len()), &theme))),
            )
            .when(!self.repos.is_empty(), |d| {
                d.child(div().flex().flex_wrap().gap_1p5().children(self.repos.iter().enumerate().map(|(i, repo)| {
                    let name = repo.clone();
                    div()
                        .id(("repo-chip", i))
                        .px_2()
                        .py_0p5()
                        .flex()
                        .items_center()
                        .gap_1()
                        .rounded(px(6.))
                        .bg(theme.field)
                        .text_size(px(12.))
                        .text_color(theme.text)
                        .cursor_pointer()
                        .hover(|s| s.bg(theme.selected))
                        .child(repo.clone())
                        .child(ui::icon(Icon::X, 11., theme.faint))
                        .on_click(cx.listener(move |this, _, _, cx| this.toggle_repo(&name, cx)))
                })))
            })
            .child(picker)
            .when(!self.github_installed, |d| {
                d.child(
                    div()
                        .flex()
                        .flex_wrap()
                        .gap_1()
                        .text_size(px(11.5))
                        .text_color(theme.faint)
                        .child("Public repositories work without GitHub.")
                        .child(
                            div()
                                .id("connect-github")
                                .text_color(theme.link)
                                .cursor_pointer()
                                .child("Connect GitHub")
                                .on_click(move |_, _, cx| store.update(cx, |store, cx| store.open_dashboard("/settings#github", cx))),
                        )
                        .child("to pick private ones and push."),
                )
            })
    }
}

fn focus_on_click(input: &Entity<TextInput>) -> impl Fn(&gpui::MouseDownEvent, &mut Window, &mut App) + 'static {
    let input = input.clone();
    move |_, window, cx| {
        let handle = input.read(cx).focus_handle(cx);
        if !handle.is_focused(window) {
            handle.focus(window, cx);
        }
    }
}

fn usable_templates(templates: &[Template]) -> Vec<Template> {
    let mut list: Vec<Template> = templates.iter().filter(|t| t.version > 0).cloned().collect();
    list.sort_by(|a, b| a.name.cmp(&b.name));
    list
}

impl Focusable for NewSandboxDialog {
    fn focus_handle(&self, cx: &App) -> FocusHandle {
        self.name.read(cx).focus_handle(cx)
    }
}

impl Render for NewSandboxDialog {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let problem = self.size_problem(cx);
        let worker = self.render_worker(cx);
        let name_row = div()
            .flex()
            .gap_3()
            .child(div().flex_1().flex().flex_col().gap_1p5().child(Self::label("Name", &theme)).child(self.field(&self.name, window, cx)))
            .when_some(worker, |d, worker| d.child(div().flex_1().child(worker)));
        let body = div()
            .id("new-sandbox-body")
            .flex_1()
            .min_h_0()
            .overflow_y_scroll()
            .flex()
            .flex_col()
            .gap_4()
            .child(self.render_start_from(cx))
            .child(name_row)
            .child(self.render_size(window, cx))
            .child(self.render_repos(window, cx))
            .children(self.render_clean(cx))
            .when_some(self.error.clone(), |d, error| {
                let link = self.error_link.clone();
                d.child(
                    div()
                        .flex()
                        .flex_wrap()
                        .items_center()
                        .gap_2()
                        .text_size(px(12.5))
                        .text_color(theme.danger)
                        .child(error)
                        .when_some(link, |d, link| {
                            let href = link.href.clone();
                            d.child(div().id("new-sandbox-error-link").text_color(theme.link).cursor_pointer().child(link.label.clone()).on_click(move |_, _, cx| cx.open_url(&href)))
                        }),
                )
            });
        div()
            .key_context("Dialog")
            .on_action(cx.listener(|this, _: &NextChoice, window, cx| this.move_focus(1, window, cx)))
            .on_action(cx.listener(|this, _: &PreviousChoice, window, cx| this.move_focus(-1, window, cx)))
            .w(px(640.))
            .max_h(window.viewport_size().height - px(140.))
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
                    .gap_2p5()
                    .child(ui::icon(Icon::Sandbox, 16., theme.muted))
                    .child(
                        div()
                            .flex()
                            .flex_col()
                            .gap_0p5()
                            .child(div().text_size(px(15.)).font_weight(FontWeight::BOLD).text_color(theme.text).child("New sandbox"))
                            .child(div().text_size(px(12.5)).text_color(theme.muted).child("A persistent Linux sandbox with Claude Code, git and a desktop, ready in seconds.")),
                    ),
            )
            .child(body)
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .pt_1()
                    .child(button("new-sandbox-cancel", "Cancel").ghost().disabled(self.pending).on_click(cx.listener(|this, _, _, cx| {
                        if !this.pending {
                            cx.emit(NewSandboxEvent::Dismiss)
                        }
                    })))
                    .child(div().flex_1().min_w_0().text_size(px(12.)).line_height(px(16.)).text_color(theme.warning).children(problem.clone()))
                    .child(
                        button("new-sandbox-create", if self.pending { "Creating…" } else { "Create sandbox" })
                            .icon(Icon::Plus)
                            .primary()
                            .disabled(self.pending || problem.is_some())
                            .on_click(cx.listener(|this, _, _, cx| this.submit(cx))),
                    ),
            )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn worker(free_mb: i64, disk_free_gb: i64) -> Worker {
        Worker {
            name: "w".into(),
            group: "default".into(),
            schedulable: true,
            connected: true,
            info: crate::api::WorkerInfo { memory_mb: free_mb, reserved_disk_gb: 0 },
            stats: crate::api::WorkerStats { disk_free_gb },
            ..Default::default()
        }
    }

    fn sizes() -> Vec<Size> {
        vec![
            Size { name: "small".into(), cpus: 2, memory_mb: 4096, disk_gb: 30, ..Default::default() },
            Size { name: "medium".into(), cpus: 4, memory_mb: 8192, disk_gb: 50, default: true, ..Default::default() },
            Size { name: "large".into(), cpus: 8, memory_mb: 16384, disk_gb: 100, ..Default::default() },
        ]
    }

    #[test]
    fn disk_advice_says_stopping_frees_growth_room() {
        let idle = worker(64 * 1024, 40);
        assert_eq!(
            fit_advice(4096., &[&idle], 50., MIN_DISK_GB).as_deref(),
            Some("There isn’t 50 GB of disk free right now (35 GB at most). Pick a smaller disk, or delete a sandbox you no longer need to make room.")
        );
        let growing = Worker { disk_growth_mb: 2048, ..worker(64 * 1024, 40) };
        let advice = fit_advice(4096., &[&growing], 50., MIN_DISK_GB).unwrap();
        assert!(advice.ends_with("Pick a smaller disk, or stop a sandbox you are not using or delete one you no longer need to make room."), "{advice}");
        let template_sized = fit_advice(4096., &[&growing], 50., 50.).unwrap();
        assert!(!template_sized.contains("Pick a smaller disk"), "{template_sized}");
    }

    #[test]
    fn names_memory_and_disk_when_both_are_short() {
        let both = worker(2699, 10);
        assert_eq!(fit_problem(4096., &[&both], 30.).as_deref(), Some("Needs 4 GB memory and 30 GB disk, 2.6 GB and 5 GB free"));
        assert_eq!(fit_problem(4096., &[&both], 5.).as_deref(), Some("Needs 4 GB memory, 2.6 GB free"));
        let room_for_smallest = worker(6758, 44);
        assert_eq!(
            fit_advice(16384., &[&room_for_smallest], 100., MIN_DISK_GB).as_deref(),
            Some("No worker has 16 GB of memory and 100 GB of disk free right now (6.6 GB and 39 GB at most). Delete a sandbox you no longer need to make room.")
        );
    }

    #[test]
    fn says_plainly_when_no_size_fits_at_all() {
        let night = Worker { disk_growth_mb: 92939, ..worker(2699, 52) };
        assert_eq!(smallest_size_problem(&[&night]).as_deref(), Some("Needs 20 GB disk, 3 GB free"));
        assert_eq!(
            fit_advice(4096., &[&night], 30., MIN_DISK_GB).as_deref(),
            Some("No sandbox fits right now, of any size (2.6 GB memory and 3 GB disk free at most). Stop a sandbox you are not using or delete one you no longer need to make room.")
        );
        let roomy = worker(2699, 52);
        assert_eq!(smallest_size_problem(&[&roomy]), None);
        assert!(member_no_room(true, true).contains("Stop a sandbox you aren’t using, pick a smaller size"));
        assert_eq!(member_no_room(false, false), "There’s no room for a new sandbox right now. Try again in a few minutes.");
    }

    #[test]
    fn default_size_falls_back_to_the_largest_that_fits() {
        let roomy = worker(64 * 1024, 500);
        assert_eq!(preferred_size(&sizes(), &[&roomy], None, true), "medium");
        let tight = worker(64 * 1024, 40);
        assert_eq!(fit_problem(8192., &[&tight], 50.).as_deref(), Some("Needs 50 GB disk, 35 GB free"));
        assert_eq!(preferred_size(&sizes(), &[&tight], None, true), "small");
        let full = worker(512, 500);
        assert_eq!(preferred_size(&sizes(), &[&full], None, true), "small");
        assert_eq!(preferred_size(&sizes(), &[], None, true), "medium");
    }

    #[test]
    fn quotas_limit_the_default_and_explain_themselves() {
        let room = Some(Need { cpus: 2., memory_mb: 4096., disk_gb: 100. });
        assert_eq!(preferred_size(&sizes(), &[], room, true), "small");
        assert_eq!(quota_problem(Need { cpus: 4., memory_mb: 8192., disk_gb: 50. }, room).as_deref(), Some("Over your limit: 2 vCPU left"));
    }

    #[test]
    fn custom_sizes_are_checked_like_the_web() {
        assert_eq!(custom_size_problem(Need { cpus: 1.5, memory_mb: 2048., disk_gb: 20. }).as_deref(), Some("vCPUs must be a whole number from 1 to 64."));
        assert_eq!(custom_size_problem(Need { cpus: 1., memory_mb: 512., disk_gb: 20. }).as_deref(), Some("Memory must be at least 1 GB."));
        assert_eq!(custom_size_problem(Need { cpus: 1., memory_mb: 2048., disk_gb: 20. }), None);
        assert_eq!(format_memory(1536.), "1.5 GB");
        assert_eq!(format_memory(512.), "512 MB");
    }

    #[test]
    fn size_hints_show_the_price_before_the_use() {
        let size: Size = serde_json::from_str(r#"{"name":"small","cpus":2,"memoryMB":4096,"diskGB":30,"price":"$0.018/h","default":true}"#).unwrap();
        assert!(size.default);
        assert_eq!(size_hint(&size), "$0.018/h · Scripts and quick fixes");
        let custom: Size = serde_json::from_str(r#"{"name":"huge","cpus":2,"memoryMB":4096,"diskGB":30}"#).unwrap();
        assert_eq!(size_hint(&custom), "");
    }

    #[test]
    fn typed_repositories_look_like_owner_and_name() {
        assert_eq!(repo_name("https://github.com/a/b.git").as_deref(), Some("a/b"));
        assert_eq!(repo_name("a b"), None);
    }
}
