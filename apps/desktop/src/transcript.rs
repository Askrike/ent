use std::collections::{HashMap, HashSet};
use std::rc::Rc;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use futures::StreamExt;
use futures::channel::mpsc;
use gpui::{
    AnimationExt, AnyElement, App, ClipboardItem, Context, Entity, FocusHandle, Focusable, FollowMode, FontWeight,
    ListAlignment, ListState, MouseButton, SharedString, Subscription, Task, Window, actions, div, list, prelude::*, px,
};
use serde_json::json;

use crate::api::{self, AppRequest, Client, LoginRequest, SecretRequest, Session, SessionEvent, SessionPrompt};
use crate::input::{InputEvent, TextInput};
use crate::markdown::{self, Block};
use crate::store::{Store, StoreEvent};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
use crate::tool_format::{self as tf, Status, TodoStatus, ToolKind};
use crate::transcript_items::{self as items, FileLookup, ImageRef, ImageSource, Lightbox, Loaded, Media, Row, ToolEntry, ToolResult, UserItem};
use crate::ui::{self, Icon, button, kbd};

actions!(
    session,
    [
        Interrupt,
        JumpToLatest,
        FocusComposer,
        LoadEarlier,
        Answer1,
        Answer2,
        Answer3,
        Answer4,
        Answer5,
        Answer6,
        Answer7,
        Answer8,
        Answer9,
        CancelPrompt,
        PageUp,
        PageDown,
        ScrollTop,
        ScrollBottom,
    ]
);

pub fn bind_keys(cx: &mut App) {
    let ctx = Some("SessionView");
    cx.bind_keys([
        crate::ui::bind("secondary-.", Interrupt, ctx),
        crate::ui::bind("secondary-l", FocusComposer, ctx),
        crate::ui::bind("secondary-down", JumpToLatest, Some("Transcript")),
        crate::ui::bind("alt-1", Answer1, ctx),
        crate::ui::bind("alt-2", Answer2, ctx),
        crate::ui::bind("alt-3", Answer3, ctx),
        crate::ui::bind("alt-4", Answer4, ctx),
        crate::ui::bind("alt-5", Answer5, ctx),
        crate::ui::bind("alt-6", Answer6, ctx),
        crate::ui::bind("alt-7", Answer7, ctx),
        crate::ui::bind("alt-8", Answer8, ctx),
        crate::ui::bind("alt-9", Answer9, ctx),
        crate::ui::bind("alt-escape", CancelPrompt, ctx),
        crate::ui::bind("pageup", PageUp, ctx),
        crate::ui::bind("pagedown", PageDown, ctx),
        crate::ui::bind("secondary-home", ScrollTop, Some("Transcript")),
        crate::ui::bind("secondary-end", ScrollBottom, Some("Transcript")),
    ]);
}

pub enum Item {
    User(Box<UserItem>),
    Assistant {
        raw: SharedString,
        blocks: Vec<Block>,
        time: Option<SharedString>,
    },
    Tools {
        entries: Vec<ToolEntry>,
        expanded: bool,
    },
    Plan {
        todos: Vec<(SharedString, TodoStatus)>,
    },
    Card {
        entry: ToolEntry,
    },
    Notice {
        text: SharedString,
    },
}

#[derive(Clone, Copy, PartialEq)]
enum Earlier {
    None,
    Available,
    Loading,
    Cut,
}

#[derive(Clone, Copy, PartialEq)]
enum Outgoing {
    Sending,
    Starting,
    Answering,
}

struct Queued {
    text: SharedString,
    from: Option<(crate::ui::Icon, SharedString)>,
}

enum Feed {
    Events(Vec<SessionEvent>),
    Ready,
    Earlier,
    Down(String),
    Prepend(Vec<SessionEvent>, bool),
    PrependFailed,
}

#[derive(Clone, PartialEq)]
enum StreamState {
    Loading,
    Live,
    Reconnecting(String),
}

pub struct SessionView {
    pub sandbox_id: String,
    pub session_id: String,
    store: Option<Entity<Store>>,
    client: Option<Client>,
    focus_handle: FocusHandle,
    list_state: ListState,
    items: Vec<Item>,
    item_ids: Vec<String>,
    seen: HashSet<String>,
    tools: HashMap<String, (usize, usize)>,
    events: Vec<SessionEvent>,
    queue: Vec<Queued>,
    sending: Vec<(SharedString, Instant)>,
    state: StreamState,
    earlier: Earlier,
    tail: usize,
    media: Media,
    lightbox: Option<Lightbox>,
    lightbox_focus: FocusHandle,
    image_rows: HashMap<String, String>,
    result_ids: HashSet<String>,
    last_plan: Option<usize>,
    mailbox_texts: HashSet<String>,
    turn_cache: Option<Turn>,
    backlog_loaded: bool,
    connected_at: Instant,
    stream_problem: String,
    outgoing: HashMap<Instant, Outgoing>,
    ticker: Option<Task<()>>,
    edge_key: (u64, u64),
    unseen: usize,
    composer: Entity<TextInput>,
    secret_name: Entity<TextInput>,
    secret_value: Entity<TextInput>,
    secret_for: Option<String>,
    prompt: Option<SessionPrompt>,
    prompt_for: Option<(bool, String)>,
    answering: bool,
    stop: Option<Arc<AtomicBool>>,
    stream_task: Option<Task<()>>,
    prompt_task: Option<Task<()>>,
    last_session: Option<Session>,
    _subscriptions: Vec<Subscription>,
    pub first_ready: Option<Instant>,
    composer_empty: bool,
}

impl SessionView {
    pub fn new(store: Entity<Store>, sandbox_id: String, session_id: String, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let client = store.read(cx).client.clone();
        let composer = cx.new(|cx| TextInput::new(cx, "Message Claude…").multiline(12));
        let mut subscriptions = vec![cx.subscribe_in(&composer, window, Self::on_composer_event)];
        let mut view_inputs = Self::secret_inputs(cx);
        subscriptions.push(cx.subscribe(&view_inputs.1, |this, _, event: &InputEvent, cx| {
            if matches!(event, InputEvent::Submit) {
                this.save_secret(cx);
            }
        }));
        subscriptions.push(cx.observe(&store, |this, store, cx| this.on_store_changed(store, cx)));
        let mut view = Self::empty(sandbox_id, session_id, composer, cx);
        std::mem::swap(&mut view.secret_name, &mut view_inputs.0);
        std::mem::swap(&mut view.secret_value, &mut view_inputs.1);
        view.store = Some(store.clone());
        view.client = client;
        view._subscriptions = subscriptions;
        view.last_session = store.read(cx).session(&view.sandbox_id, &view.session_id).cloned();
        let (sandbox_id, session_id) = (view.sandbox_id.clone(), view.session_id.clone());
        store.update(cx, |store, cx| store.load_messages(&sandbox_id, &session_id, cx));
        view.connect(cx);
        view.refresh_prompt(cx);
        view.mark_read(cx);
        view
    }

    pub fn from_events(events: Vec<SessionEvent>, cx: &mut Context<Self>) -> Self {
        let composer = cx.new(|cx| TextInput::new(cx, "Message Claude…").multiline(12));
        let mut view = Self::empty("bench".into(), "bench".into(), composer, cx);
        view.state = StreamState::Live;
        view.ingest(events, cx);
        view
    }

    fn secret_inputs(cx: &mut Context<Self>) -> (Entity<TextInput>, Entity<TextInput>) {
        (cx.new(|cx| TextInput::new(cx, "NAME")), cx.new(|cx| TextInput::new(cx, "Paste it here").masked()))
    }

    fn save_secret(&mut self, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let Some(session) = self.session(cx).cloned() else { return };
        let Some(request) = store.read(cx).secret_request_for_session(&session).cloned() else { return };
        let name = self.secret_name.read(cx).text().trim().to_string();
        let value = self.secret_value.read(cx).text().to_string();
        if let Some(problem) = secret_problem(&name, &value) {
            store.update(cx, |store, cx| store.toast("Check the secret first", Some(problem.into()), true, cx));
            return;
        }
        store.update(cx, |store, cx| store.answer_secret_request(request, name, value, cx));
    }

    fn empty(sandbox_id: String, session_id: String, composer: Entity<TextInput>, cx: &mut Context<Self>) -> Self {
        let (secret_name, secret_value) = Self::secret_inputs(cx);
        let list_state = ListState::new(2, ListAlignment::Top, px(600.));
        list_state.set_follow_mode(FollowMode::Tail);
        Self {
            sandbox_id,
            session_id,
            store: None,
            client: None,
            focus_handle: cx.focus_handle(),
            list_state,
            items: Vec::new(),
            item_ids: Vec::new(),
            seen: HashSet::new(),
            tools: HashMap::new(),
            events: Vec::new(),
            queue: Vec::new(),
            sending: Vec::new(),
            state: StreamState::Loading,
            earlier: Earlier::None,
            tail: 200,
            media: Media::default(),
            lightbox: None,
            lightbox_focus: cx.focus_handle(),
            image_rows: HashMap::new(),
            result_ids: HashSet::new(),
            last_plan: None,
            mailbox_texts: HashSet::new(),
            turn_cache: None,
            backlog_loaded: false,
            connected_at: Instant::now(),
            stream_problem: String::new(),
            outgoing: HashMap::new(),
            ticker: None,
            edge_key: (0, 0),
            unseen: 0,
            composer,
            secret_name,
            secret_value,
            secret_for: None,
            prompt: None,
            prompt_for: None,
            answering: false,
            stop: None,
            stream_task: None,
            prompt_task: None,
            last_session: None,
            _subscriptions: Vec::new(),
            first_ready: None,
            composer_empty: true,
        }
    }

    pub fn list_state(&self) -> &ListState {
        &self.list_state
    }

    pub fn item_count(&self) -> usize {
        self.items.len()
    }

    pub fn composer(&self) -> &Entity<TextInput> {
        &self.composer
    }

    pub fn focus_composer(&self, window: &mut Window, cx: &mut App) {
        let handle = self.composer.read(cx).focus_handle(cx);
        handle.focus(window, cx);
    }

    fn session<'a>(&self, cx: &'a App) -> Option<&'a Session> {
        self.store.as_ref()?.read(cx).session(&self.sandbox_id, &self.session_id)
    }

    fn on_store_changed(&mut self, store: Entity<Store>, cx: &mut Context<Self>) {
        let fresh = store.read(cx).session(&self.sandbox_id, &self.session_id).cloned();
        if fresh != self.last_session {
            let prompt_key = |s: &Option<Session>| s.as_ref().map(|s| (s.waiting, s.waiting_for.clone(), s.working));
            let refetch = prompt_key(&fresh) != prompt_key(&self.last_session);
            self.last_session = fresh;
            if refetch {
                self.refresh_prompt(cx);
            }
            cx.notify();
        }
        if self.client.is_none() && store.read(cx).client.is_some() {
            self.client = store.read(cx).client.clone();
            self.connect(cx);
        }
    }

    fn connect(&mut self, cx: &mut Context<Self>) {
        if let Some(stop) = self.stop.take() {
            stop.store(true, Ordering::Relaxed);
        }
        let Some(client) = self.client.clone() else {
            return;
        };
        let stop = Arc::new(AtomicBool::new(false));
        self.stop = Some(stop.clone());
        self.connected_at = Instant::now();
        let path = format!("{}/events?tail={}", api::session_path(&self.sandbox_id, &self.session_id), self.tail);
        let (tx, mut rx) = mpsc::unbounded::<Feed>();
        std::thread::Builder::new()
            .name("ent-session".into())
            .spawn(move || {
                let mut attempt = 0u32;
                loop {
                    let mut pending: Vec<SessionEvent> = Vec::new();
                    let mut ready = false;
                    let result = client.stream(&path, &stop, |name, data| match name {
                        "message" => {
                            if let Ok(event) = serde_json::from_str::<SessionEvent>(data) {
                                pending.push(event);
                                if ready || pending.len() >= 256 {
                                    let _ = tx.unbounded_send(Feed::Events(std::mem::take(&mut pending)));
                                }
                            }
                        }
                        "ready" => {
                            ready = true;
                            if !pending.is_empty() {
                                let _ = tx.unbounded_send(Feed::Events(std::mem::take(&mut pending)));
                            }
                            let _ = tx.unbounded_send(Feed::Ready);
                        }
                        "earlier" => {
                            let _ = tx.unbounded_send(Feed::Earlier);
                        }
                        "error" => {
                            let message = serde_json::from_str::<serde_json::Value>(data)
                                .ok()
                                .and_then(|v| v.get("error").and_then(|e| e.as_str()).map(String::from))
                                .unwrap_or_default();
                            let _ = tx.unbounded_send(Feed::Down(message));
                        }
                        _ => {}
                    });
                    if !pending.is_empty() {
                        let _ = tx.unbounded_send(Feed::Events(pending));
                    }
                    if stop.load(Ordering::Relaxed) {
                        return;
                    }
                    let message = match result {
                        Err(error) if error.status == 404 || error.status == 409 || error.status == 401 => {
                            let _ = tx.unbounded_send(Feed::Down(error.message));
                            return;
                        }
                        Err(error) => error.message,
                        Ok(_) => "Reconnecting…".into(),
                    };
                    attempt = if ready { 1 } else { attempt + 1 };
                    if tx.unbounded_send(Feed::Down(message)).is_err() {
                        return;
                    }
                    let wait = Duration::from_millis(500 * 2u64.pow(attempt.min(5))).min(Duration::from_secs(15));
                    let until = Instant::now() + wait;
                    while Instant::now() < until {
                        if stop.load(Ordering::Relaxed) {
                            return;
                        }
                        std::thread::sleep(Duration::from_millis(100));
                    }
                }
            })
            .ok();
        self.stream_task = Some(cx.spawn(async move |this, cx| {
            while let Some(first) = rx.next().await {
                let mut batch = vec![first];
                while let Ok(more) = rx.try_recv() {
                    batch.push(more);
                }
                if this.update(cx, |this, cx| this.apply_feed(batch, cx)).is_err() {
                    break;
                }
            }
        }));
    }

    fn apply_feed(&mut self, batch: Vec<Feed>, cx: &mut Context<Self>) {
        let mut events = Vec::new();
        for feed in batch {
            match feed {
                Feed::Events(more) => events.extend(more),
                Feed::Ready => {
                    if self.first_ready.is_none() {
                        self.first_ready = Some(Instant::now());
                    }
                    self.state = StreamState::Live;
                    self.backlog_loaded = true;
                    self.stream_problem.clear();
                }
                Feed::Earlier => {
                    if self.earlier == Earlier::None && !self.earlier_done() {
                        self.earlier = Earlier::Available;
                        self.list_state.remeasure_items(0..1);
                    }
                }
                Feed::Down(message) => {
                    self.stream_problem = message.clone();
                    self.state = StreamState::Reconnecting(if message.is_empty() { "Reconnecting…".into() } else { message })
                }
                Feed::Prepend(earlier, more) => self.prepend(earlier, more),
                Feed::PrependFailed => {
                    self.earlier = Earlier::Available;
                    self.list_state.remeasure_items(0..1);
                }
            }
        }
        if !events.is_empty() {
            self.ingest(events, cx);
        }
        cx.notify();
    }

    fn earlier_done(&self) -> bool {
        self.tail > 200
    }

    pub fn ingest(&mut self, events: Vec<SessionEvent>, cx: &mut Context<Self>) {
        let before = self.items.len();
        let mut changed: Vec<usize> = Vec::new();
        let mut rebuild = false;
        for event in events {
            if !self.seen.insert(event.id.clone()) {
                continue;
            }
            match event.kind.as_str() {
                "queued" => {
                    if !event.text.trim().is_empty() {
                        self.sending.retain(|(t, _)| t.trim() != event.text.trim());
                    }
                    let from = event.from.as_ref().and_then(|f| tf::from_label(&f.kind, &f.sender, &f.routine)).map(|(icon, label)| (icon, SharedString::from(label)));
                    self.queue.push(Queued { text: event.text.clone().into(), from });
                    continue;
                }
                "dequeued" => {
                    if !self.queue.is_empty() {
                        self.queue.remove(0);
                    }
                    continue;
                }
                "unqueued" => {
                    let index = self.queue.iter().position(|q| q.text.as_ref() == event.text).unwrap_or(0);
                    if index < self.queue.len() {
                        self.queue.remove(index);
                    }
                    continue;
                }
                "rewound" => {
                    let removed: HashSet<&str> = event.removed.iter().map(String::as_str).collect();
                    self.events.retain(|e| !removed.contains(e.id.split(':').next().unwrap_or_default()));
                    rebuild = true;
                    continue;
                }
                "notice" if event.text == "Interrupted" => self.queue.clear(),
                "user" => {
                    let text = event.text.trim();
                    self.sending.retain(|(t, _)| t.trim() != text);
                }
                _ => {}
            }
            if rebuild {
                self.events.push(event);
                continue;
            }
            if let Some(index) = self.push_event(&event) {
                changed.push(index);
            }
            self.events.push(event);
        }
        if rebuild {
            self.rebuild();
            return;
        }
        let after = self.items.len();
        if after > before {
            self.list_state.splice(before + 1..before + 1, after - before);
            if !self.list_state.is_following_tail() && self.state == StreamState::Live {
                self.unseen += after - before;
            }
        }
        changed.sort_unstable();
        changed.dedup();
        for index in changed.into_iter().filter(|i| *i < before) {
            self.list_state.remeasure_items(index + 1..index + 2);
        }
        cx.notify();
    }

    fn reset_items(&mut self) {
        self.items.clear();
        self.item_ids.clear();
        self.tools.clear();
        self.result_ids.clear();
        self.last_plan = None;
        self.image_rows.clear();
    }

    fn rebuild(&mut self) {
        let events = std::mem::take(&mut self.events);
        self.reset_items();
        for event in &events {
            self.push_event(event);
        }
        self.events = events;
        self.list_state.reset(self.items.len() + 2);
    }

    fn origin(&self) -> String {
        self.client.as_ref().map(|c| c.base.to_string()).unwrap_or_default()
    }

    fn event_images(&self, event: &SessionEvent) -> Vec<ImageRef> {
        let base = api::session_path(&self.sandbox_id, &self.session_id);
        event
            .images
            .iter()
            .enumerate()
            .map(|(i, image)| {
                if !image.data.is_empty() {
                    ImageRef {
                        key: format!("data:{}:{i}", event.id).into(),
                        source: ImageSource::Data { media_type: image.media_type.clone(), data: image.data.as_str().into() },
                        size: image.size,
                        deferred: false,
                        caption: None,
                    }
                } else {
                    ImageRef {
                        key: format!("ref:{}", image.reference).into(),
                        source: ImageSource::Remote { path: format!("{base}/images/{}", api::escape(&image.reference)), media_type: image.media_type.clone() },
                        size: image.size,
                        deferred: !image.preview,
                        caption: None,
                    }
                }
            })
            .collect()
    }

    fn push_event(&mut self, event: &SessionEvent) -> Option<usize> {
        match event.kind.as_str() {
            "user" => {
                if event.text.trim().is_empty() && event.images.is_empty() {
                    return None;
                }
                let (text, files) = tf::split_attachments(event.text.trim());
                let from = event.from.as_ref().and_then(|f| tf::from_label(&f.kind, &f.sender, &f.routine)).map(|(icon, label)| (icon, SharedString::from(label)));
                let long = tf::is_long_prompt(&text);
                let item = UserItem {
                    text: text.into(),
                    files,
                    from,
                    images: self.event_images(event),
                    time: tf::local_timestamp(&event.time).map(SharedString::from),
                    long,
                    show_all: false,
                };
                self.add(event, Item::User(Box::new(item)));
                None
            }
            "assistant" => {
                if event.text.trim().is_empty() {
                    return None;
                }
                let blocks = markdown::with_link_cards(markdown::parse(&event.text), &self.origin());
                let time = tf::local_timestamp(&event.time).map(SharedString::from);
                self.add(event, Item::Assistant { raw: event.text.clone().into(), blocks, time });
                None
            }
            "tool_use" => {
                let entry = ToolEntry::from_use(&event.tool, &event.input);
                if entry.kind == ToolKind::Todo
                    && let Some(todos) = tf::parse_todos(&event.input)
                {
                    let previous = self.last_plan;
                    self.last_plan = Some(self.items.len());
                    self.add(event, Item::Plan { todos: todos.into_iter().map(|(t, s)| (t.into(), s)).collect() });
                    return previous;
                }
                if !tf::groupable(&event.tool) {
                    let index = self.items.len();
                    self.add(event, Item::Card { entry });
                    if !event.tool_use_id.is_empty() {
                        self.tools.insert(event.tool_use_id.clone(), (index, usize::MAX));
                    }
                    return None;
                }
                let (index, position, changed) = self.push_tool(event, entry);
                if !event.tool_use_id.is_empty() {
                    self.tools.insert(event.tool_use_id.clone(), (index, position));
                }
                changed
            }
            "tool_result" => {
                let mut result = self.tool_result(event);
                if !event.tool_use_id.is_empty() {
                    self.result_ids.insert(event.tool_use_id.clone());
                }
                if let Some(&(index, position)) = self.tools.get(&event.tool_use_id) {
                    let origin = self.origin();
                    let target = match self.items.get_mut(index) {
                        Some(Item::Tools { entries, .. }) => entries.get_mut(position),
                        Some(Item::Card { entry }) => Some(entry),
                        _ => None,
                    };
                    if let Some(entry) = target {
                        if entry.kind == ToolKind::Agent {
                            result.blocks = Some(markdown::with_link_cards(markdown::parse(&result.text), &origin));
                        }
                        entry.result = Some(result);
                        return Some(index);
                    }
                }
                self.push_tool(event, ToolEntry::from_result(result)).2
            }
            "notice" => {
                if event.text.trim().is_empty() {
                    return None;
                }
                self.add(event, Item::Notice { text: event.text.clone().into() });
                None
            }
            _ => None,
        }
    }

    fn tool_result(&self, event: &SessionEvent) -> ToolResult {
        let images = self.event_images(event);
        let text = tf::visible_result_text(event.text.trim_end(), images.len());
        ToolResult { error: event.is_error || tf::reports_failure(&text), text: text.into(), truncated: event.truncated, images, blocks: None }
    }

    fn push_tool(&mut self, event: &SessionEvent, entry: ToolEntry) -> (usize, usize, Option<usize>) {
        let last = self.items.len().saturating_sub(1);
        if let Some(Item::Tools { entries, .. }) = self.items.last_mut() {
            entries.push(entry);
            return (last, entries.len() - 1, Some(last));
        }
        let index = self.items.len();
        self.add(event, Item::Tools { entries: vec![entry], expanded: false });
        (index, 0, None)
    }

    fn add(&mut self, event: &SessionEvent, item: Item) {
        self.items.push(item);
        self.item_ids.push(event.id.clone());
    }

    fn refresh_prompt(&mut self, cx: &mut Context<Self>) {
        let session = self.session(cx).cloned();
        let Some(session) = session else {
            self.prompt = None;
            return;
        };
        if !session.waiting || !session.sign_in.is_empty() {
            if self.prompt.take().is_some() {
                cx.notify();
            }
            self.prompt_for = None;
            return;
        }
        let key = (session.waiting, session.waiting_for.clone());
        if self.prompt_for.as_ref() == Some(&key) && self.prompt.is_some() {
            return;
        }
        self.prompt_for = Some(key);
        self.load_prompt(cx);
    }

    fn load_prompt(&mut self, cx: &mut Context<Self>) {
        let Some(client) = self.client.clone() else { return };
        let path = format!("{}/prompt", api::session_path(&self.sandbox_id, &self.session_id));
        let task = cx.background_executor().spawn(async move { client.get::<SessionPrompt>(&path) });
        self.prompt_task = Some(cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if let Ok(prompt) = result {
                    let still_waiting = this.session(cx).is_some_and(|s| s.waiting);
                    this.prompt = still_waiting.then_some(prompt);
                    cx.notify();
                }
            })
            .ok();
        }));
    }

    fn mark_read(&mut self, cx: &mut Context<Self>) {
        let Some(client) = self.client.clone() else { return };
        let path = format!("{}/read", api::session_path(&self.sandbox_id, &self.session_id));
        cx.background_executor()
            .spawn(async move {
                let _ = client.post_unit(&path, json!({ "opened": true }));
            })
            .detach();
    }

    fn on_composer_event(&mut self, _: &Entity<TextInput>, event: &InputEvent, window: &mut Window, cx: &mut Context<Self>) {
        match event {
            InputEvent::Submit => self.submit(window, cx),
            InputEvent::Changed => {
                let empty = self.composer.read(cx).text().trim().is_empty();
                if empty != self.composer_empty {
                    self.composer_empty = empty;
                    cx.notify();
                }
            }
            InputEvent::Cancel => {
                if self.composer.read(cx).is_empty() {
                    self.focus_handle.focus(window, cx);
                }
            }
            _ => {}
        }
    }

    fn submit(&mut self, _: &mut Window, cx: &mut Context<Self>) {
        let text = self.composer.read(cx).text().trim().to_string();
        if text.is_empty() {
            return;
        }
        let Some(store) = self.store.clone() else { return };
        let typed_answer = self.prompt.as_ref().is_some_and(|p| p.input);
        self.composer.update(cx, |c, cx| c.set_text("", cx));
        self.sending.push((text.clone().into(), Instant::now()));
        self.list_state.set_follow_mode(FollowMode::Tail);
        self.unseen = 0;
        cx.notify();
        let base = api::session_path(&self.sandbox_id, &self.session_id);
        let restore = text.clone();
        let task = store.update(cx, |store, cx| {
            store.call(cx, move |c| {
                if typed_answer {
                    c.post_unit(&format!("{base}/input"), json!({ "text": text }))
                } else {
                    let key = format!("desktop-{}-{}", std::process::id(), crate::time::now_nanos());
                    c.post_unit(&format!("{base}/messages"), json!({ "text": text, "mode": "queue", "idempotencyKey": key }))
                }
            })
        });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                if let Err(error) = result {
                    this.sending.retain(|(t, _)| t.as_ref() != restore);
                    if this.composer.read(cx).is_empty() {
                        this.composer.update(cx, |c, cx| c.set_text(restore.clone(), cx));
                    }
                    if let Some(store) = this.store.clone() {
                        store.update(cx, |store, cx| store.fail("Could not send your message", error, cx));
                    }
                } else if typed_answer {
                    this.prompt = None;
                    this.sending.retain(|(t, _)| t.as_ref() != restore);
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

    fn interrupt(&mut self, _: &Interrupt, _: &mut Window, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let path = format!("{}/interrupt", api::session_path(&self.sandbox_id, &self.session_id));
        store.update(cx, |store, cx| {
            store.act(cx, "Could not interrupt Claude", move |c| c.post_unit(&path, json!({})), |store, _, cx| {
                store.toast("Interrupted Claude", None, false, cx);
            });
        });
    }

    fn answer(&mut self, index: usize, cx: &mut Context<Self>) {
        let Some(prompt) = self.prompt.clone() else { return };
        let options: Vec<_> = prompt.options.iter().filter(|o| !o.keys().is_empty() || o.typed()).collect();
        let Some(option) = options.get(index) else { return };
        if option.typed() {
            self.prompt = Some(SessionPrompt { input: true, ..prompt.clone() });
            cx.notify();
            return;
        }
        let keys = option.keys();
        let expect = json!({
            "title": prompt.title,
            "question": prompt.question,
            "options": prompt.options.iter().map(|o| o.label.clone()).collect::<Vec<_>>(),
        });
        self.send_keys(keys, Some(expect), cx);
    }

    fn send_keys(&mut self, keys: Vec<String>, expect: Option<serde_json::Value>, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        self.answering = true;
        cx.notify();
        let path = format!("{}/keys", api::session_path(&self.sandbox_id, &self.session_id));
        let body = match expect {
            Some(expect) => json!({ "keys": keys, "expect": expect }),
            None => json!({ "keys": keys }),
        };
        let task = store.update(cx, |store, cx| store.call(cx, move |c| c.post_unit(&path, body)));
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.answering = false;
                match result {
                    Ok(()) => {
                        this.prompt = None;
                        this.prompt_for = None;
                    }
                    Err(error) => {
                        if let Some(store) = this.store.clone() {
                            store.update(cx, |store, cx| store.fail("Could not answer", error, cx));
                        }
                        this.load_prompt(cx);
                    }
                }
                cx.notify();
            })
            .ok();
            cx.background_executor().timer(Duration::from_millis(700)).await;
            this.update(cx, |this, cx| {
                this.prompt_for = None;
                this.refresh_prompt(cx);
            })
            .ok();
        })
        .detach();
    }

    fn load_earlier(&mut self, _: &LoadEarlier, _: &mut Window, cx: &mut Context<Self>) {
        if self.earlier != Earlier::Available {
            return;
        }
        let Some(client) = self.client.clone() else { return };
        self.earlier = Earlier::Loading;
        self.list_state.remeasure_items(0..1);
        cx.notify();
        let path = format!("{}/events?tail=2000", api::session_path(&self.sandbox_id, &self.session_id));
        let (tx, mut rx) = mpsc::unbounded::<Feed>();
        std::thread::Builder::new()
            .name("ent-session-earlier".into())
            .spawn(move || {
                let stop = AtomicBool::new(false);
                let mut collected: Vec<SessionEvent> = Vec::new();
                let mut more = false;
                let mut sent = false;
                let _ = client.stream(&path, &stop, |name, data| match name {
                    "message" => {
                        if let Ok(event) = serde_json::from_str::<SessionEvent>(data) {
                            collected.push(event);
                        }
                    }
                    "earlier" => more = true,
                    "ready" if !sent => {
                        sent = true;
                        let _ = tx.unbounded_send(Feed::Prepend(std::mem::take(&mut collected), more));
                        stop.store(true, Ordering::Relaxed);
                    }
                    _ => {}
                });
                if !sent {
                    let _ = tx.unbounded_send(Feed::PrependFailed);
                }
            })
            .ok();
        cx.spawn(async move |this, cx| {
            if let Some(feed) = rx.next().await {
                this.update(cx, |this, cx| this.apply_feed(vec![feed], cx)).ok();
            }
        })
        .detach();
    }

    fn prepend(&mut self, backlog: Vec<SessionEvent>, more: bool) {
        self.tail = 2000;
        self.earlier = if more { Earlier::Cut } else { Earlier::None };
        let first = self.events.first().map(|e| e.id.clone());
        let cutoff = first.as_ref().and_then(|id| backlog.iter().position(|e| &e.id == id)).unwrap_or(0);
        if cutoff == 0 {
            self.list_state.remeasure_items(0..1);
            return;
        }
        let top = self.list_state.logical_scroll_top();
        let anchor = top.item_ix.checked_sub(1).and_then(|i| self.item_ids.get(i).cloned());
        let mut merged: Vec<SessionEvent> = backlog.into_iter().take(cutoff).filter(|e| !matches!(e.kind.as_str(), "queued" | "dequeued" | "unqueued")).collect();
        for event in &merged {
            self.seen.insert(event.id.clone());
        }
        merged.append(&mut self.events);
        self.events = merged;
        self.rebuild();
        self.list_state.set_follow_mode(FollowMode::Normal);
        let row = anchor.and_then(|id| self.item_ids.iter().position(|i| *i == id)).map(|i| i + 1).unwrap_or(1);
        self.list_state.scroll_to(gpui::ListOffset { item_ix: row, offset_in_item: top.offset_in_item });
    }

    fn jump_to_latest(&mut self, _: &JumpToLatest, _: &mut Window, cx: &mut Context<Self>) {
        self.list_state.set_follow_mode(FollowMode::Tail);
        self.unseen = 0;
        cx.notify();
    }

    fn page(&mut self, direction: f32, window: &mut Window, cx: &mut Context<Self>) {
        let height = self.list_state.viewport_bounds().size.height;
        let distance = if height > px(0.) { height * 0.85 } else { window.viewport_size().height * 0.6 };
        self.list_state.scroll_by(distance * direction);
        cx.notify();
    }

    fn hold_rows_in_place(&self) {
        let top = self.list_state.logical_scroll_top();
        self.list_state.scroll_to(top);
    }

    pub fn toggle_group(&mut self, index: usize, cx: &mut Context<Self>) {
        if let Some(Item::Tools { expanded, .. }) = self.items.get_mut(index) {
            *expanded = !*expanded;
            if *expanded {
                self.hold_rows_in_place();
            }
            self.list_state.remeasure_items(index + 1..index + 2);
            cx.notify();
        }
    }

    pub fn toggle_entry(&mut self, index: usize, position: usize, cx: &mut Context<Self>) {
        let entry = match self.items.get_mut(index) {
            Some(Item::Tools { entries, .. }) => entries.get_mut(position),
            Some(Item::Card { entry }) => Some(entry),
            _ => None,
        };
        if let Some(entry) = entry {
            entry.expanded = !entry.expanded;
            if entry.expanded {
                entry.ensure_body();
                self.hold_rows_in_place();
            }
            self.list_state.remeasure_items(index + 1..index + 2);
            cx.notify();
        }
    }

    pub fn toggle_user(&mut self, index: usize, cx: &mut Context<Self>) {
        if let Some(Item::User(item)) = self.items.get_mut(index) {
            item.show_all = !item.show_all;
            self.hold_rows_in_place();
            self.list_state.remeasure_items(index + 1..index + 2);
            cx.notify();
        }
    }

    fn remeasure_for(&mut self, key: &str) {
        let Some(id) = self.image_rows.get(key) else { return };
        if let Some(index) = self.item_ids.iter().rposition(|i| i == id) {
            self.list_state.remeasure_items(index + 1..index + 2);
        }
    }

    fn request_image(&mut self, image: &ImageRef, item_id: &str, cx: &mut Context<Self>) {
        if self.media.images.contains_key(&image.key) || (image.deferred && !self.media.requested.contains(&image.key)) {
            return;
        }
        let Some(client) = self.client.clone() else { return };
        let key = image.key.clone();
        self.media.images.insert(key.clone(), Loaded::Loading);
        self.image_rows.insert(key.to_string(), item_id.to_string());
        let source = image.source.clone();
        let task = cx.background_executor().spawn(async move { load_picture(&client, source) });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                let loaded = match result {
                    Some((image, width, height)) => Loaded::Ready { image, width, height },
                    None => Loaded::Failed,
                };
                this.media.images.insert(key.clone(), loaded);
                this.remeasure_for(&key);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    fn request_file(&mut self, token: &str, item_id: &str, cx: &mut Context<Self>) {
        if self.media.files.contains_key(token) {
            return;
        }
        let Some(client) = self.client.clone() else { return };
        self.media.files.insert(token.to_string(), FileLookup::Loading);
        let key = format!("file-token:{token}");
        self.image_rows.insert(key.clone(), item_id.to_string());
        let path = format!("/api/v1/files/{}", api::escape(token));
        let token = token.to_string();
        let task = cx.background_executor().spawn(async move { client.get::<items::FileInfo>(&path) });
        cx.spawn(async move |this, cx| {
            let result = task.await;
            this.update(cx, |this, cx| {
                this.media.files.insert(token, match result {
                    Ok(info) => FileLookup::Ready(info),
                    Err(_) => FileLookup::Gone,
                });
                this.remeasure_for(&key);
                cx.notify();
            })
            .ok();
        })
        .detach();
    }

    pub fn load_image(&mut self, key: SharedString, cx: &mut Context<Self>) {
        self.media.requested.insert(key);
        cx.notify();
    }

    pub fn retry_image(&mut self, key: SharedString, cx: &mut Context<Self>) {
        self.media.images.remove(&key);
        self.media.requested.insert(key);
        cx.notify();
    }

    fn prepare_media(&mut self, index: usize, cx: &mut Context<Self>) {
        let Some(item_id) = self.item_ids.get(index).cloned() else { return };
        let mut images: Vec<ImageRef> = Vec::new();
        let mut files: Vec<(String, String)> = Vec::new();
        match self.items.get(index) {
            Some(Item::User(item)) => {
                images.extend(item.images.iter().cloned());
                images.extend(item.files.iter().filter(|f| tf::is_image_name(&f.name)).map(|f| items::upload_image(&self.sandbox_id, f)));
            }
            Some(Item::Tools { entries, .. }) => {
                images.extend(entries.iter().filter_map(|e| e.result.as_ref()).flat_map(|r| r.images.iter().cloned()));
            }
            Some(Item::Card { entry }) => images.extend(entry.result.iter().flat_map(|r| r.images.iter().cloned())),
            Some(Item::Assistant { blocks, .. }) => {
                for block in blocks {
                    if let Block::FileCard { token, href, .. } = block {
                        files.push((token.clone(), href.clone()));
                    }
                }
            }
            _ => {}
        }
        for (token, href) in files {
            self.request_file(&token, &item_id, cx);
            if let Some(FileLookup::Ready(info)) = self.media.files.get(&token)
                && let Some(preview) = items::file_preview_image(&href, info)
            {
                images.push(preview);
            }
        }
        for image in images {
            self.request_image(&image, &item_id, cx);
        }
    }

    pub fn open_lightbox(&mut self, pictures: Vec<ImageRef>, index: usize, window: &mut Window, cx: &mut Context<Self>) {
        for picture in &pictures {
            self.media.requested.insert(picture.key.clone());
            self.request_image(picture, "", cx);
        }
        self.lightbox = Some(Lightbox { pictures, index });
        self.lightbox_focus.focus(window, cx);
        cx.notify();
    }

    pub fn step_lightbox(&mut self, delta: isize, cx: &mut Context<Self>) {
        if delta == 0 {
            self.close_lightbox(cx);
            return;
        }
        if let Some(lightbox) = self.lightbox.as_mut() {
            let count = lightbox.pictures.len() as isize;
            if count > 1 {
                lightbox.index = ((lightbox.index as isize + delta).rem_euclid(count)) as usize;
            }
        }
        cx.notify();
    }

    pub fn close_lightbox(&mut self, cx: &mut Context<Self>) {
        self.lightbox = None;
        cx.notify();
    }

    pub fn follow_link(&mut self, url: &str, cx: &mut Context<Self>) {
        let origin = self.origin();
        match markdown::classify(url, &origin) {
            markdown::LinkTarget::File { href, .. } => self.open_file(&href, false, cx),
            markdown::LinkTarget::Session { sandbox, session_id } => self.open_session_link(&sandbox, &session_id, cx),
            markdown::LinkTarget::LocalPort { port, path } => {
                if let Some(store) = self.store.clone() {
                    let sandbox_id = self.sandbox_id.clone();
                    store.update(cx, |store, cx| store.open_port_at(sandbox_id, port, path, cx));
                }
            }
            markdown::LinkTarget::Site(path) => match self.store.clone() {
                Some(store) => store.update(cx, |store, cx| store.open_dashboard(&path, cx)),
                None => cx.open_url(&format!("{origin}{path}")),
            },
            markdown::LinkTarget::External(url) => cx.open_url(&url),
        }
    }

    pub fn open_file(&mut self, href: &str, download: bool, cx: &mut Context<Self>) {
        let origin = self.origin();
        cx.open_url(&format!("{origin}{href}{}", if download { "?download" } else { "" }));
    }

    pub fn open_session_link(&mut self, sandbox: &str, session_id: &str, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let found = store
            .read(cx)
            .sessions
            .iter()
            .find(|s| (s.id == session_id || (session_id.len() >= 8 && s.id.starts_with(session_id))) && (s.sandbox_name == sandbox || s.sandbox_id == sandbox))
            .map(|s| (s.sandbox_id.clone(), s.id.clone()));
        let path = format!("/sandboxes/{}/sessions/{}", api::escape(sandbox), api::escape(session_id));
        store.update(cx, |store, cx| match found {
            Some((sandbox_id, id)) => cx.emit(StoreEvent::OpenSession(sandbox_id, id)),
            None => store.open_dashboard(&path, cx),
        });
    }

    pub fn download_upload(&mut self, dir: String, name: String, cx: &mut Context<Self>) {
        let (Some(client), Some(store)) = (self.client.clone(), self.store.clone()) else { return };
        let path = format!("{}/uploads/{}/{}", api::sandbox_path(&self.sandbox_id), dir, api::escape(&name));
        let shown = name.clone();
        let task = cx.background_executor().spawn(async move {
            let bytes = client.get_bytes(&path).map_err(|e| e.message)?;
            let home = std::env::var_os("HOME").or_else(|| std::env::var_os("USERPROFILE")).map(std::path::PathBuf::from).unwrap_or_default();
            let folder = home.join("Downloads");
            std::fs::create_dir_all(&folder).map_err(|e| e.to_string())?;
            let mut target = folder.join(&name);
            let mut n = 1;
            while target.exists() {
                target = folder.join(format!("{n}-{name}"));
                n += 1;
            }
            std::fs::write(&target, bytes).map_err(|e| e.to_string())?;
            Ok::<_, String>(target)
        });
        cx.spawn(async move |_, cx| {
            let result = task.await;
            store
                .update(cx, |store, cx| match result {
                    Ok(target) => store.toast(format!("Downloaded {shown}"), Some(target.display().to_string()), false, cx),
                    Err(error) => store.toast("Could not download the file", Some(error), true, cx),
                });
        })
        .detach();
    }

    fn turn(&self) -> Turn {
        let session = self.last_session.as_ref();
        let running = session.is_some_and(|s| s.running);
        let mut working = session.is_some_and(|s| s.running && (s.working || (!s.waiting && s.pending > 0)));
        let waiting = session.is_some_and(|s| s.running && !s.working && s.waiting);
        if working && ends_interrupted(&self.events) {
            working = false;
        }
        if !self.sending.is_empty() && !waiting && self.backlog_loaded {
            working = true;
        }
        let activity = if (working || waiting) && self.backlog_loaded { self.current_activity() } else { None };
        let kind = activity.map(|e| tf::tool_kind(&e.tool));
        let question = kind == Some(ToolKind::Question);
        let signing_in = (running && session.is_some_and(|s| !s.sign_in.is_empty())) || matches!(kind, Some(ToolKind::Login | ToolKind::Connect | ToolKind::Secret));
        let phrase = activity.map(|e| SharedString::from(tf::tool_phrase(&e.tool, &e.input, Status::Running)));
        let since = self.events.iter().rev().find(|e| e.kind == "user").and_then(|e| crate::time::parse_rfc3339(&e.time));
        let sent = self.sending.iter().map(|(_, at)| crate::time::now() - at.elapsed().as_secs() as i64).max();
        let since = match (since, sent) {
            (Some(prompted), Some(sent)) if prompted >= sent && prompted - sent < 10 => Some(sent),
            (a, b) => a.max(b),
        };
        Turn { running, working, waiting, question, signing_in, activity: phrase, since }
    }

    fn current_activity(&self) -> Option<&SessionEvent> {
        for event in self.events.iter().rev() {
            match event.kind.as_str() {
                "tool_use" if !event.tool_use_id.is_empty() && !self.result_ids.contains(&event.tool_use_id) => return Some(event),
                "user" | "assistant" => return None,
                _ => {}
            }
        }
        None
    }

    fn sandbox_state(&self, cx: &App) -> String {
        self.store.as_ref().and_then(|s| s.read(cx).sandbox(&self.sandbox_id).map(|s| s.state.clone())).unwrap_or_else(|| "running".into())
    }

    fn outgoing_rows(&self) -> Vec<(SharedString, Option<(crate::ui::Icon, SharedString)>, Option<Outgoing>)> {
        let mut rows: Vec<_> = self.queue.iter().filter(|q| !q.text.trim().is_empty()).map(|q| (q.text.clone(), q.from.clone(), None)).collect();
        rows.retain(|(text, _, _)| !self.mailbox_texts.contains(text.trim()));
        rows.extend(self.sending.iter().filter(|(text, _)| !self.mailbox_texts.contains(text.trim())).map(|(text, at)| (text.clone(), None, Some(self.outgoing.get(at).copied().unwrap_or(Outgoing::Sending)))));
        rows
    }

    fn sync_edges(&mut self, cx: &mut Context<Self>) {
        use std::hash::{Hash, Hasher};
        let running = self.last_session.as_ref().is_some_and(|s| s.running);
        let answering = self.prompt.is_some() || self.last_session.as_ref().is_some_and(|s| s.waiting);
        let sending: Vec<Instant> = self.sending.iter().map(|(_, at)| *at).collect();
        self.outgoing.retain(|at, _| sending.contains(at));
        for at in sending {
            self.outgoing.entry(at).or_insert(if !running { Outgoing::Starting } else if answering { Outgoing::Answering } else { Outgoing::Sending });
        }
        self.mailbox_texts = self.store.as_ref().map(|s| s.read(cx).waiting_messages(&self.session_id).into_iter().map(|m| m.text.trim().to_string()).collect()).unwrap_or_default();
        let turn = self.turn();
        self.turn_cache = Some(turn.clone());
        let mut footer = std::collections::hash_map::DefaultHasher::new();
        for (text, from, state) in self.outgoing_rows() {
            text.hash(&mut footer);
            from.map(|f| f.1).hash(&mut footer);
            state.map(|s| s as u8).hash(&mut footer);
        }
        (turn.working, turn.waiting, turn.question, turn.signing_in, turn.activity.is_some(), turn.running, self.backlog_loaded, ends_unfinished(&self.events)).hash(&mut footer);
        let keys = (self.earlier as u64, footer.finish());
        if keys.0 != self.edge_key.0 {
            self.list_state.remeasure_items(0..1);
        }
        if keys.1 != self.edge_key.1 {
            let last = self.items.len() + 1;
            self.list_state.remeasure_items(last..last + 1);
        }
        self.edge_key = keys;
    }

    fn render_row(&mut self, row: usize, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        if row == 0 {
            return self.render_top(cx);
        }
        if row > self.items.len() {
            return self.render_footer(cx);
        }
        self.render_item(row - 1, window, cx)
    }

    fn render_top(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let content: Option<AnyElement> = match self.earlier {
            Earlier::None => None,
            Earlier::Cut => Some(div().text_size(px(12.)).text_color(theme.faint).child("Older messages are not shown").into_any_element()),
            Earlier::Available | Earlier::Loading => {
                let loading = self.earlier == Earlier::Loading;
                Some(
                    button("load-earlier", if loading { "Loading earlier messages…" } else { "Show earlier messages" })
                        .small()
                        .ghost()
                        .disabled(loading)
                        .on_click(cx.listener(|this, _, window, cx| this.load_earlier(&LoadEarlier, window, cx)))
                        .into_any_element(),
                )
            }
        };
        div().w_full().flex().justify_center().when_some(content, |d, content| d.pt_3().child(content)).into_any_element()
    }

    fn render_footer(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let turn = self.turn();
        let sandbox_running = self.sandbox_state(cx) == "running";
        let rows = self.outgoing_rows();
        let stopped = sandbox_running && !turn.running && !turn.working && !turn.waiting && self.backlog_loaded && self.sending.is_empty() && ends_unfinished(&self.events);
        let show_working = turn.working && !turn.question && !turn.signing_in && self.backlog_loaded;
        let mut column = div().w_full().max_w(px(760.)).min_w_0().flex().flex_col().gap(px(14.));
        for (i, (text, from, state)) in rows.into_iter().enumerate() {
            let (body, files) = tf::split_attachments(&text);
            let (icon, label): (AnyElement, &str) = match state {
                None => (crate::ui::icon(crate::ui::Icon::Clock, 11., theme.faint).into_any_element(), "Queued"),
                Some(Outgoing::Starting) => (items::spinner(SharedString::from(format!("out-{i}")), 10., theme.faint), "Starting Claude…"),
                Some(Outgoing::Answering) => (items::spinner(SharedString::from(format!("out-{i}")), 10., theme.faint), "Answering Claude’s question…"),
                Some(Outgoing::Sending) => (items::spinner(SharedString::from(format!("out-{i}")), 10., theme.faint), "Sending…"),
            };
            column = column.child(
                div()
                    .w_full()
                    .flex()
                    .flex_col()
                    .items_end()
                    .gap_1()
                    .when_some(from, |d, (icon, label)| {
                        d.child(div().flex().items_center().gap_1().pr_1().text_size(px(11.5)).font_weight(FontWeight::MEDIUM).text_color(theme.faint).child(crate::ui::icon(icon, 11., theme.faint)).child(label))
                    })
                    .when(!files.is_empty(), |d| {
                        d.child(div().flex().flex_wrap().justify_end().gap_2().children(files.iter().map(|f| {
                            div().px_2().py_1().rounded(px(8.)).border_1().border_color(theme.border).bg(theme.surface).text_size(px(12.)).text_color(theme.muted).child(f.name.clone())
                        })))
                    })
                    .when(!body.is_empty(), |d| {
                        d.child(
                            div()
                                .min_w_0()
                                .max_w(px(640.))
                                .px(px(13.))
                                .py(px(9.))
                                .rounded_tl(px(16.))
                                .rounded_tr(px(16.))
                                .rounded_bl(px(16.))
                                .rounded_br(px(4.))
                                .bg(theme.user_bg)
                                .border_1()
                                .border_color(theme.border)
                                .opacity(0.8)
                                .text_size(px(14.5))
                                .line_height(px(21.5))
                                .text_color(theme.text)
                                .when(tf::is_long_prompt(&body), |d| d.line_clamp(12))
                                .child(body),
                        )
                    })
                    .child(div().flex().items_center().gap(px(5.)).text_size(px(11.5)).text_color(theme.faint).child(icon).child(label)),
            );
        }
        if stopped {
            column = column.child(items::notice(&"Claude stopped before finishing this turn. Send a message to pick it up again.".into(), &theme));
        }
        if show_working {
            let elapsed = turn.since.map(|since| tf::format_elapsed(crate::time::now() - since)).unwrap_or_default();
            column = column.child(
                div()
                    .flex()
                    .items_center()
                    .gap(px(10.))
                    .py_1()
                    .text_size(px(13.))
                    .text_color(theme.muted)
                    .child(div().flex().gap(px(4.)).children((0..3).map(|i| {
                        div().size(px(5.)).rounded_full().bg(theme.accent).with_animation(
                            SharedString::from(format!("working-dot-{i}")),
                            gpui::Animation::new(Duration::from_millis(1200)).repeat(),
                            move |d, delta| {
                                let phase = (delta + 1. - i as f32 * 0.2).rem_euclid(1.);
                                d.opacity(0.3 + 0.7 * (1. - (phase * 2. - 1.).abs()))
                            },
                        )
                    })))
                    .child(div().min_w_0().truncate().child(turn.activity.clone().unwrap_or_else(|| "Claude is working…".into())))
                    .when(!elapsed.is_empty(), |d| d.child(div().flex_none().font_family(MONO_FONT).text_size(px(12.)).text_color(theme.faint).child(elapsed))),
            );
        }
        if turn.question {
            column = column.child(div().flex().items_center().gap_2().text_size(px(13.)).text_color(theme.accent).child(crate::ui::icon(crate::ui::Icon::Help, 13., theme.accent)).child("Waiting for your answer"));
        }
        div().w_full().flex().justify_center().px_8().pt(px(20.)).pb_4().child(column).into_any_element()
    }

    fn render_item(&mut self, index: usize, _: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        self.prepare_media(index, cx);
        let theme = *cx.theme();
        let turn = self.turn_cache.clone().unwrap_or_else(|| self.turn());
        let view = cx.entity().downgrade();
        let link_view = view.clone();
        let links: items::LinkHandler = Rc::new(move |url: &str, _: &mut Window, cx: &mut App| {
            let url = url.to_string();
            link_view.update(cx, |this, cx| this.follow_link(&url, cx)).ok();
        });
        let empty = Vec::new();
        let sessions = match &self.store {
            Some(store) => &store.read(cx).sessions,
            None => &empty,
        };
        let Some(item) = self.items.get(index) else {
            return div().into_any_element();
        };
        let row = Row { index, theme: &theme, view, media: &self.media, working: turn.working || turn.waiting, sessions, sandbox_id: &self.sandbox_id, links };
        let content = match item {
            Item::User(user) => items::user_message(&row, user),
            Item::Assistant { raw, blocks, time } => items::assistant_message(&row, raw, blocks, time.as_ref()),
            Item::Tools { entries, expanded } => items::tool_group(&row, entries, *expanded),
            Item::Card { entry } => items::card_tool(&row, entry, turn.question && entry.result.is_none()),
            Item::Plan { todos } => items::plan_card(&row, todos, self.last_plan == Some(index)),
            Item::Notice { text } => items::notice(text, &theme),
        };
        let gap = match item {
            Item::Tools { .. } | Item::Card { .. } | Item::Notice { .. } | Item::Plan { .. } => 10.,
            _ => 20.,
        };
        div()
            .w_full()
            .flex()
            .justify_center()
            .px_8()
            .pt(px(gap))
            .child(div().w_full().max_w(px(760.)).min_w_0().child(content))
            .into_any_element()
    }

    fn render_transcript(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let turn = self.turn();
        let sandbox_state = self.sandbox_state(cx);
        let sandbox_running = sandbox_state == "running";
        let session = self.last_session.clone();
        let sandbox_name: String = session.as_ref().map(|s| s.sandbox_name.clone()).filter(|n| !n.is_empty()).unwrap_or_else(|| self.sandbox_id.clone());
        let outgoing = self.outgoing_rows();
        let empty_so_far = self.items.is_empty() && outgoing.is_empty();
        let starting = empty_so_far && session.as_ref().is_some_and(|s| s.starting);
        let overdue = self.connected_at.elapsed() > Duration::from_secs(2);
        let loading = sandbox_running && !self.backlog_loaded && !overdue && !starting && outgoing.is_empty();
        let mailbox_waiting = self.store.as_ref().map(|s| s.read(cx).waiting_messages(&self.session_id).len()).unwrap_or(0);
        let centered = |content: gpui::Div| div().flex_1().flex().flex_col().items_center().justify_center().gap_2().p_8().child(content).into_any_element();
        let spinner_line = |id: &'static str, text: String| {
            div().flex().items_center().gap_2().text_size(px(13.)).text_color(theme.faint).child(items::spinner(id, 14., theme.faint)).child(text)
        };
        if self.ticker.is_none() && turn.working {
            self.ticker = Some(cx.spawn(async move |this, cx| {
                loop {
                    cx.background_executor().timer(Duration::from_secs(1)).await;
                    let keep = this
                        .update(cx, |this, cx| {
                            let working = this.turn().working;
                            if working {
                                cx.notify();
                            } else {
                                this.ticker = None;
                            }
                            working
                        })
                        .unwrap_or(false);
                    if !keep {
                        break;
                    }
                }
            }));
        }
        let body: AnyElement = if starting {
            let prompt = session.as_ref().map(|s| s.first_prompt.clone()).unwrap_or_default();
            centered(
                div()
                    .w_full()
                    .max_w(px(760.))
                    .flex()
                    .flex_col()
                    .items_end()
                    .gap_6()
                    .when(!prompt.trim().is_empty(), |d| {
                        d.child(div().max_w(px(640.)).px(px(13.)).py(px(9.)).rounded(px(16.)).bg(theme.user_bg).border_1().border_color(theme.border).text_size(px(14.5)).line_height(px(21.5)).text_color(theme.text).line_clamp(12).child(tf::split_attachments(&prompt).0))
                    })
                    .child(div().w_full().flex().justify_center().child(spinner_line("starting-spin", format!("Starting Claude in {sandbox_name}…")))),
            )
        } else if loading {
            let text = if self.stream_problem.is_empty() { "Loading transcript…".to_string() } else { format!("Can’t load the transcript yet: {}. Retrying…", self.stream_problem) };
            centered(div().child(spinner_line("loading-spin", text)))
        } else if empty_so_far && !self.backlog_loaded && !sandbox_running {
            let word = match sandbox_state.as_str() {
                "stopped" | "error" => "stopped",
                "stopping" => "stopping",
                _ => "starting",
            };
            let hint = format!("Its transcript shows once it runs.{}", if sandbox_state == "stopped" && mailbox_waiting == 0 { " A message sent below starts it." } else { "" });
            centered(
                div()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_1p5()
                    .child(crate::ui::icon(crate::ui::Icon::Message, 22., theme.faint))
                    .child(div().text_size(px(14.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(format!("{sandbox_name} is {word}")))
                    .child(div().text_size(px(13.)).text_color(theme.muted).child(hint)),
            )
        } else if empty_so_far && !self.backlog_loaded && (!self.stream_problem.is_empty() || mailbox_waiting > 0 || session.as_ref().is_some_and(|s| !s.first_prompt.is_empty())) {
            let text = if self.stream_problem.is_empty() {
                format!("Waiting for {sandbox_name} to send the transcript. It may be busy; the messages show here as soon as it answers.")
            } else {
                format!("Can’t load the transcript yet: {}. Retrying…", self.stream_problem)
            };
            centered(div().max_w(px(520.)).child(spinner_line("waiting-spin", text)))
        } else if empty_so_far {
            centered(
                div()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_1p5()
                    .child(crate::ui::icon(crate::ui::Icon::Message, 22., theme.faint))
                    .child(div().text_size(px(14.)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child("No messages yet"))
                    .child(div().text_size(px(13.)).text_color(theme.muted).child("Say something below to get Claude going.")),
            )
        } else {
            list(self.list_state.clone(), cx.processor(|this, row, window, cx| this.render_row(row, window, cx))).flex_1().size_full().into_any_element()
        };
        let showing_list = !starting && !loading && !empty_so_far;
        let scrolled_up = showing_list && !self.list_state.is_following_tail();
        let away_from_top = showing_list && self.list_state.logical_scroll_top().item_ix > 1;
        let reconnecting = match &self.state {
            StreamState::Reconnecting(problem) if sandbox_running => Some(problem.clone()),
            _ => None,
        };
        let _ = window;
        div()
            .key_context("Transcript")
            .relative()
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .child(body)
            .when(scrolled_up, |d| {
                let label = if self.unseen > 0 { format!("{} new", self.unseen) } else { "Jump to latest".into() };
                d.child(
                    div().absolute().bottom_3().w_full().flex().justify_center().child(
                        div()
                            .id("jump-latest")
                            .flex()
                            .items_center()
                            .gap(px(6.))
                            .h(px(30.))
                            .px_3()
                            .rounded_full()
                            .bg(theme.accent)
                            .text_color(theme.accent_text)
                            .text_size(px(12.5))
                            .font_weight(FontWeight::MEDIUM)
                            .shadow_md()
                            .cursor_pointer()
                            .hover(|s| s.opacity(0.9))
                            .child(crate::ui::icon(crate::ui::Icon::ArrowDown, 14., theme.accent_text))
                            .child(label)
                            .on_click(cx.listener(|this, _, window, cx| this.jump_to_latest(&JumpToLatest, window, cx))),
                    ),
                )
            })
            .when(away_from_top, |d| {
                d.child(
                    div().absolute().top_2().right_4().child(
                        crate::ui::icon_button("scroll-top", crate::ui::Icon::ArrowUp, &theme)
                            .tooltip(items::tip("Scroll to top"))
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.list_state.scroll_to(gpui::ListOffset { item_ix: 0, offset_in_item: px(0.) });
                                cx.notify();
                            })),
                    ),
                )
            })
            .when_some(reconnecting, |d, problem| {
                let hint = if problem.is_empty() || problem == "Reconnecting…" { "Transcript stream".to_string() } else { format!("Transcript stream: {problem}") };
                d.child(
                    div().absolute().top_2().left_0().right_0().flex().justify_center().child(
                        div()
                            .id("reconnecting")
                            .flex()
                            .items_center()
                            .gap(px(6.))
                            .h(px(24.))
                            .px_2p5()
                            .rounded_full()
                            .bg(theme.elevated)
                            .border_1()
                            .border_color(theme.border)
                            .text_size(px(12.))
                            .text_color(theme.warning)
                            .tooltip(items::tip(hint))
                            .child(crate::ui::dot(theme.warning))
                            .child("Reconnecting…"),
                    ),
                )
            })
            .into_any_element()
    }

    fn mailbox_row(&self, index: usize, message: api::QueuedMessage, busy: bool, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let label = if message.status == "delivering" {
            "Sending"
        } else if message.interrupts() {
            "Next"
        } else {
            "Queued"
        };
        let from = (message.kind != "person").then(|| message.sender());
        let pending = message.pending();
        let held = pending && message.state_detail == "waiting for the terminal draft";
        let problem = delivery_problem(&message);
        let send_now = pending && !message.interrupts() && !held;
        let detail = queue_detail(&message);
        let (now_id, cancel_id) = (message.id.clone(), message.id.clone());
        let icon: AnyElement = if message.status == "delivering" || busy {
            items::spinner(SharedString::from(format!("mailbox-spin-{index}")), 12., theme.faint)
        } else {
            crate::ui::icon(if message.kind == "slack" { crate::ui::Icon::Slack } else { crate::ui::Icon::Clock }, 13., theme.faint).into_any_element()
        };
        div()
            .id(("mailbox", index))
            .flex()
            .flex_wrap()
            .items_center()
            .gap_2()
            .pl_3()
            .pr_1()
            .py(px(3.))
            .min_h(px(34.))
            .rounded(px(10.))
            .bg(theme.user_bg)
            .tooltip(items::tip(detail))
            .child(icon)
            .child(div().flex_none().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(label))
            .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.muted).child(message.text.clone()))
            .when_some(from, |d, from| d.child(div().flex_none().max_w(px(180.)).truncate().text_size(px(12.)).text_color(theme.faint).child(from)))
            .when(!busy && send_now, |d| {
                d.child(button(("queued-now", index), "Send now").small().ghost().on_click(cx.listener(move |this, _, _, cx| this.send_now(now_id.clone(), cx))))
            })
            .when(!busy && pending, |d| {
                d.child(button(("queued-cancel", index), "Cancel").small().ghost().on_click(cx.listener(move |this, _, _, cx| this.cancel_queued(cancel_id.clone(), cx))))
            })
            .when(!problem.is_empty(), |d| d.child(div().w_full().pb_1().text_size(px(12.)).text_color(theme.warning).child(problem)))
            .when(held, |d| d.child(div().w_full().pb_1().text_size(px(12.)).text_color(theme.faint).child("Waits until the text typed in the terminal is sent or cleared")))
            .into_any_element()
    }

    fn troubled_row(&self, index: usize, message: api::QueuedMessage, busy: bool, theme: &Theme, cx: &mut Context<Self>) -> AnyElement {
        let expired = message.status == "expired";
        let hint = if expired { "Not delivered within 24 h".to_string() } else { message_state_text(&message) };
        let (again_id, dismiss_id) = (message.id.clone(), message.id.clone());
        div()
            .id(("troubled", index))
            .flex()
            .items_center()
            .gap_2()
            .pl_3()
            .pr_1()
            .min_h(px(34.))
            .rounded(px(10.))
            .bg(theme.user_bg)
            .tooltip(items::tip(hint))
            .child(if busy { items::spinner(SharedString::from(format!("troubled-spin-{index}")), 12., theme.faint) } else { crate::ui::icon(crate::ui::Icon::Alert, 13., theme.danger).into_any_element() })
            .child(div().flex_none().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.danger).child(if expired { "Expired" } else { "Not sent" }))
            .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.muted).child(message.text.clone()))
            .when(!busy, |d| {
                d.child(button(("troubled-again", index), "Send again").small().ghost().on_click(cx.listener(move |this, _, _, cx| this.send_again(again_id.clone(), cx))))
                    .child(
                        crate::ui::icon_button(("troubled-dismiss", index), crate::ui::Icon::X, theme)
                            .tooltip(items::tip("Dismiss"))
                            .on_click(cx.listener(move |this, _, _, cx| this.dismiss_message(dismiss_id.clone(), cx))),
                    )
            })
            .into_any_element()
    }

    fn send_again(&mut self, message_id: String, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let (sandbox_id, session_id) = (self.sandbox_id.clone(), self.session_id.clone());
        store.update(cx, |store, cx| store.resend_message(&sandbox_id, &session_id, message_id, cx));
    }

    fn dismiss_message(&mut self, message_id: String, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        store.update(cx, |store, cx| store.dismiss_message(message_id, cx));
    }

    fn send_now(&mut self, message_id: String, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let (sandbox_id, session_id) = (self.sandbox_id.clone(), self.session_id.clone());
        store.update(cx, |store, cx| store.send_message_now(&sandbox_id, &session_id, message_id, cx));
    }

    fn cancel_queued(&mut self, message_id: String, cx: &mut Context<Self>) {
        let Some(store) = self.store.clone() else { return };
        let (sandbox_id, session_id) = (self.sandbox_id.clone(), self.session_id.clone());
        store.update(cx, |store, cx| store.cancel_message(&sandbox_id, &session_id, message_id, cx));
    }

    fn render_header(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let session = self.session(cx).cloned();
        let title: SharedString = session.as_ref().map(|s| s.display_title().to_string()).unwrap_or_else(|| "Session".into()).into();
        let sandbox: SharedString = session.as_ref().map(|s| s.sandbox_name.clone()).unwrap_or_default().into();
        let model: SharedString = session.as_ref().filter(|s| !s.model.is_empty()).map(|s| if s.subagent_model.is_empty() { crate::models::label(&s.model) } else { format!("{} · {}", crate::models::label(&s.model), crate::models::subagent_label(&s.subagent_model)) }).unwrap_or_default().into();
        let asks = match (&self.store, &session) {
            (Some(store), Some(s)) => store.read(cx).session_needs_you(s),
            _ => false,
        };
        let (label, color) = session_status(session.as_ref(), asks, &theme);
        let working = session.as_ref().is_some_and(|s| s.working);
        div()
            .id("session-toolbar")
            .flex_none()
            .h(px(crate::workspace::TOOLBAR_HEIGHT))
            .px_4()
            .flex()
            .items_center()
            .gap_2()
            .border_b_1()
            .border_color(theme.border)
            .on_click(|event, window, _| {
                if event.click_count() == 2 {
                    window.titlebar_double_click();
                }
            })
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .child(div().text_size(px(13.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).truncate().child(title))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1()
                            .text_size(px(11.5))
                            .text_color(theme.faint)
                            .child(sandbox)
                            .when(!model.is_empty(), |d| d.child("·").child(model)),
                    ),
            )
            .when(!label.is_empty(), |d| d.child(ui::chip(label, color)))
            .child(div().w_1())
            .when(working, |d| {
                d.child(button("interrupt", "Stop").icon(Icon::Stop).small().on_click(cx.listener(|this, _, window, cx| this.interrupt(&Interrupt, window, cx))))
            })
            .child(
                ui::icon_button("session-terminal", Icon::Terminal, &theme)
                    .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Open a terminal in this sandbox")).into())
                    .on_click(|_, window, cx| window.dispatch_action(Box::new(crate::workspace::OpenTerminal), cx)),
            )
            .into_any_element()
    }

    fn render_attention(&mut self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let theme = *cx.theme();
        let store = self.store.clone()?;
        let session = self.session(cx).cloned()?;
        if let Some(login) = store.read(cx).login_for_session(&session).cloned() {
            return Some(render_login_card(login, store, &theme, cx).into_any_element());
        }
        if let Some(request) = store.read(cx).app_request_for_session(&session).cloned() {
            return Some(render_app_card(request, store, &theme).into_any_element());
        }
        if let Some(request) = store.read(cx).secret_request_for_session(&session).cloned() {
            if self.secret_for.as_deref() != Some(request.id.as_str()) {
                self.secret_for = Some(request.id.clone());
                let name = request.name.clone();
                self.secret_name.update(cx, |input, cx| input.set_text(name, cx));
                self.secret_value.update(cx, |input, cx| input.set_text("", cx));
            }
            return Some(self.render_secret_card(request, store, &theme, cx).into_any_element());
        }
        if !session.waiting {
            return None;
        }
        let card = div()
            .w_full()
            .max_w(px(780.))
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border)
            .bg(theme.surface)
            .shadow_md()
            .p_4()
            .flex()
            .flex_col()
            .gap_2();
        let Some(prompt) = self.prompt.clone() else {
            return Some(
                card.child(div().text_size(px(13.)).text_color(theme.muted).child("Reading what Claude is asking…"))
                    .into_any_element(),
            );
        };
        let heading: SharedString = [prompt.title.as_str(), prompt.question.as_str()]
            .into_iter()
            .find(|s| !s.trim().is_empty())
            .unwrap_or("Claude is waiting for you")
            .to_string()
            .into();
        let mut body: Vec<String> = prompt.body.clone();
        if !prompt.title.is_empty() && !prompt.question.is_empty() {
            body.push(prompt.question.clone());
        }
        let options: Vec<_> = prompt.options.iter().filter(|o| !o.keys().is_empty() || o.typed()).cloned().collect();
        let answering = self.answering;
        let mut card = card
            .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(heading))
            .children(body.into_iter().take(8).map(|line| div().text_size(px(13.)).text_color(theme.muted).child(line)));
        if prompt.input {
            card = card.child(div().text_size(px(12.)).text_color(theme.link).child("Type your answer in the message box below and press Enter."));
        } else if options.is_empty() {
            if !prompt.screen.is_empty() {
                let screen = prompt.screen.iter().rev().take(14).rev().cloned().collect::<Vec<_>>().join("\n");
                card = card.child(
                    div().rounded(px(6.)).bg(theme.code_bg).p_2().font_family(MONO_FONT).text_size(px(11.5)).text_color(theme.muted).child(screen),
                );
            }
            let keys: [(&str, &[&str]); 5] = [("Enter", &["Enter"]), ("1", &["1"]), ("2", &["2"]), ("3", &["3"]), ("Esc", &["Escape"])];
            card = card.child(div().flex().gap_2().children(keys.into_iter().map(|(label, keys)| {
                let keys: Vec<String> = keys.iter().map(|k| k.to_string()).collect();
                button(SharedString::from(format!("key-{label}")), label)
                    .small()
                    .disabled(answering)
                    .on_click(cx.listener(move |this, _, _, cx| this.send_keys(keys.clone(), None, cx)))
            })));
        } else {
            card = card.child(div().flex().flex_col().gap_1().children(options.into_iter().enumerate().map(|(i, option)| {
                let label: SharedString = if option.label == "(current)" { "Now".into() } else { option.label.clone().into() };
                let detail = option.detail.clone();
                let selected = option.selected;
                div()
                    .id(("prompt-option", i))
                    .flex()
                    .items_center()
                    .gap_3()
                    .px_3()
                    .py_2()
                    .rounded(px(10.))
                    .bg(if selected { theme.accent_soft } else { theme.field })
                    .when(!answering, |d| d.cursor_pointer().hover(|s| s.bg(theme.selected)))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().text_size(px(13.)).text_color(theme.text).child(label))
                            .when(!detail.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(detail))),
                    )
                    .child(kbd(&format!("alt-{}", i + 1), cx))
                    .on_click(cx.listener(move |this, _, _, cx| this.answer(i, cx)))
            })));
            card = card.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(button("prompt-cancel", "Cancel").small().shortcut("alt-escape").disabled(answering).on_click(cx.listener(|this, _, _, cx| {
                        this.send_keys(vec!["Escape".into()], None, cx)
                    })))
                    .when(prompt.closes_in > 0, |d| {
                        d.child(div().text_size(px(12.)).text_color(theme.faint).child(format!("Closes on its own in {}s", prompt.closes_in)))
                    }),
            );
        }
        Some(card.into_any_element())
    }
}

fn session_status(session: Option<&Session>, asks: bool, theme: &Theme) -> (SharedString, gpui::Hsla) {
    match session {
        None => (SharedString::default(), theme.faint),
        Some(_) if asks => ("Needs you".into(), theme.warning),
        Some(s) if s.starting => ("Starting".into(), theme.link),
        Some(s) if s.working => ("Working".into(), theme.link),
        Some(_) => (SharedString::default(), theme.faint),
    }
}

fn render_login_card(login: LoginRequest, store: Entity<Store>, theme: &Theme, _: &mut Context<SessionView>) -> impl IntoElement {
    let site: SharedString = login.site.clone().into();
    let reason = login.reason.clone();
    let state = login.state.clone();
    let detail = if !login.failure.is_empty() { login.failure.clone() } else { login.detail.clone() };
    let command = format!("ent signin {}", login.id);
    let form = format!("/sandboxes/{}/logins/{}", api::escape(&login.sandbox_name), api::escape(&login.id));
    let (l1, l2, l3) = (login.clone(), login.clone(), login.clone());
    let (s1, s2, s3) = (store.clone(), store.clone(), store.clone());
    div()
        .w_full()
        .max_w(px(780.))
        .rounded(px(14.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .shadow_md()
        .p_4()
        .flex()
        .flex_col()
        .gap_2()
        .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(format!("Claude asks you to sign in to {site}")))
        .when(!reason.is_empty(), |d| d.child(div().text_size(px(13.)).text_color(theme.muted).child(reason)))
        .when(!detail.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(detail)))
        .child(
            div()
                .flex()
                .flex_wrap()
                .gap_2()
                .when(state != "signing_in", |d| {
                    d.child(button("login-password", "Enter username and password…").primary().small().on_click({ let store = store.clone(); move |_, _, cx| store.update(cx, |store, cx| store.open_dashboard(&form, cx)) }))
                        .child(button("login-here", "Sign in on a remote desktop").small().on_click(move |_, _, cx| {
                            s1.update(cx, |store, cx| {
                                store.answer_login(l1.clone(), "here", cx);
                                cx.emit(StoreEvent::ShowDesktop(l1.sandbox_id.clone()));
                            });
                        }))
                })
                .when(state == "signing_in", |d| {
                    d.child(button("login-done", "I've signed in").primary().small().on_click(move |_, _, cx| {
                        s2.update(cx, |store, cx| store.answer_login(l2.clone(), "done", cx));
                    }))
                })
                .child(button("login-copy", "Copy from my browser…").small().on_click({
                    let store = store.clone();
                    move |_, _, cx| {
                        cx.write_to_clipboard(ClipboardItem::new_string(command.clone()));
                        store.update(cx, |store, cx| {
                            store.toast("Copied the command", Some(format!("Run {command} in a terminal on this computer.")), false, cx)
                        });
                    }
                }))
                .child(button("login-decline", "Decline").ghost().small().on_click(move |_, _, cx| {
                    s3.update(cx, |store, cx| store.answer_login(l3.clone(), "decline", cx));
                })),
        )
}

impl SessionView {
    fn render_secret_card(&self, request: SecretRequest, store: Entity<Store>, theme: &Theme, cx: &mut Context<Self>) -> impl IntoElement {
        let field = |input: &Entity<TextInput>| {
            div()
                .rounded(px(8.))
                .border_1()
                .border_color(theme.border)
                .bg(theme.app)
                .px_3()
                .py_1p5()
                .text_size(px(13.))
                .line_height(px(20.))
                .text_color(theme.text)
                .child(input.clone())
        };
        let label = |text: &'static str| div().text_size(px(12.)).text_color(theme.muted).child(text);
        let typed = self.secret_name.read(cx).text().trim().to_string();
        let renamed = !typed.is_empty() && typed != request.name;
        let declined = request.clone();
        div()
            .w_full()
            .max_w(px(780.))
            .rounded(px(14.))
            .border_1()
            .border_color(theme.border)
            .bg(theme.surface)
            .shadow_md()
            .p_4()
            .flex()
            .flex_col()
            .gap_2()
            .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(format!("Claude needs a secret: {}", request.name)))
            .when(!request.reason.is_empty(), |d| d.child(div().text_size(px(13.)).text_color(theme.muted).child(request.reason.clone())))
            .child(label("Name"))
            .child(field(&self.secret_name))
            .when(renamed, |d| d.child(div().text_size(px(12.)).text_color(theme.faint).child(format!("Claude asked for {}", request.name))))
            .child(label("Value"))
            .child(field(&self.secret_value))
            .child(div().text_size(px(12.)).text_color(theme.faint).child("Saved encrypted in Settings › Environment and set in all your sandboxes. Claude gets the name, never the value."))
            .child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap_2()
                    .child(button("secret-save", "Save").primary().small().on_click(cx.listener(|this, _, _, cx| this.save_secret(cx))))
                    .child(button("secret-decline", "Decline").ghost().small().on_click(move |_, _, cx| {
                        store.update(cx, |store, cx| store.decline_secret_request(declined.clone(), cx));
                    })),
            )
    }
}

fn secret_problem(name: &str, value: &str) -> Option<&'static str> {
    if name.is_empty() {
        return Some("Give it a name, like OPENAI_API_KEY.");
    }
    let mut chars = name.chars();
    let first_ok = chars.next().is_some_and(|c| c.is_ascii_alphabetic() || c == '_');
    if !first_ok || !name.chars().all(|c| c.is_ascii_alphanumeric() || c == '_') {
        return Some("Use letters, digits and _ only, not starting with a digit.");
    }
    if value.trim().is_empty() {
        return Some("Paste a value first.");
    }
    None
}

fn render_app_card(request: AppRequest, store: Entity<Store>, theme: &Theme) -> impl IntoElement {
    let pay = request.pay();
    let title = if pay { "Claude needs a payment to continue".to_string() } else { format!("Claude wants to connect {}", request.app_label()) };
    let host = api::host_of(&request.connect_url);
    let hint = if pay {
        format!("Pay on {host}, in your browser. Then press I've paid and Claude runs the step again.")
    } else {
        format!("{} opens in your browser. Claude carries on by itself once it's connected.", request.app_label())
    };
    let url = request.connect_url.clone();
    let (paid, declined) = (request.clone(), request.clone());
    let (s1, s2) = (store.clone(), store);
    div()
        .w_full()
        .max_w(px(780.))
        .rounded(px(14.))
        .border_1()
        .border_color(theme.border)
        .bg(theme.surface)
        .shadow_md()
        .p_4()
        .flex()
        .flex_col()
        .gap_2()
        .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(title))
        .when(pay, |d| d.child(div().text_size(px(13.)).text_color(theme.text).child(request.app_name.clone())))
        .when(!request.reason.is_empty(), |d| d.child(div().text_size(px(13.)).text_color(theme.muted).child(request.reason.clone())))
        .when(!request.error.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.danger).child(request.error.clone())))
        .child(div().text_size(px(12.)).text_color(theme.faint).child(hint))
        .child(
            div()
                .flex()
                .flex_wrap()
                .gap_2()
                .child(button("app-open", if pay { "Pay" } else { "Connect" }).icon(Icon::External).primary().small().on_click(move |_, _, cx| cx.open_url(&url)))
                .when(pay, |d| {
                    d.child(button("app-paid", "I've paid").small().on_click(move |_, _, cx| {
                        s1.update(cx, |store, cx| store.answer_app_request(paid.clone(), "paid", cx));
                    }))
                })
                .child(button("app-decline", "Decline").ghost().small().on_click(move |_, _, cx| {
                    s2.update(cx, |store, cx| store.answer_app_request(declined.clone(), "decline", cx));
                })),
        )
}

pub(crate) fn render_block(index: usize, block_ix: usize, block: &Block, theme: &Theme) -> AnyElement {
    items::markdown_block(&format!("md-{index}-{block_ix}"), block, theme, 14., None)
}

#[derive(Clone)]
struct Turn {
    running: bool,
    working: bool,
    waiting: bool,
    question: bool,
    signing_in: bool,
    activity: Option<SharedString>,
    since: Option<i64>,
}

fn ends_unfinished(events: &[SessionEvent]) -> bool {
    for event in events.iter().rev() {
        match event.kind.as_str() {
            "assistant" | "notice" | "rewound" => return false,
            "user" | "tool_use" | "tool_result" => return true,
            _ => {}
        }
    }
    false
}

fn ends_interrupted(events: &[SessionEvent]) -> bool {
    for event in events.iter().rev() {
        match event.kind.as_str() {
            "notice" if event.text == "Interrupted" => return true,
            "user" | "assistant" | "tool_use" => return false,
            _ => {}
        }
    }
    false
}

fn load_picture(client: &Client, source: ImageSource) -> Option<(Arc<gpui::Image>, u32, u32)> {
    let (bytes, media_type) = match source {
        ImageSource::Data { media_type, data } => {
            use base64::Engine as _;
            (base64::engine::general_purpose::STANDARD.decode(data.as_bytes()).ok()?, media_type)
        }
        ImageSource::Remote { path, media_type } => (client.get_bytes(&path).ok()?, media_type),
    };
    let (width, height) = items::decode_dimensions(&bytes)?;
    let format = items::image_format(&media_type, &bytes)?;
    Some((Arc::new(gpui::Image::from_bytes(format, bytes)), width, height))
}

fn upper_first(text: &str) -> String {
    let mut chars = text.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().collect::<String>() + chars.as_str(),
        None => String::new(),
    }
}

fn delivery_problem(message: &api::QueuedMessage) -> String {
    let detail = message.state_detail.trim();
    if message.status != "pending" || detail.is_empty() {
        return String::new();
    }
    let lower = detail.to_lowercase();
    let first = lower.split(':').next().unwrap_or("");
    if lower.starts_with("could not ") || lower.starts_with("there's no room") || (!first.contains(':') && first.contains(" can't start ")) {
        upper_first(detail)
    } else {
        String::new()
    }
}

fn message_state_text(message: &api::QueuedMessage) -> String {
    match message.status.as_str() {
        "expired" => "Expired".into(),
        "failed" if message.error.is_empty() => "Failed".into(),
        "failed" => format!("Failed: {}", message.error),
        "delivering" if message.state_detail.is_empty() => "Sending…".into(),
        "delivering" => message.state_detail.clone(),
        _ if message.state_detail == "waiting for the terminal draft" => "Waits until the text typed in the terminal is sent or cleared".into(),
        _ if message.interrupts() && message.state_detail.is_empty() => "Interrupting Claude".into(),
        _ if message.state_detail.is_empty() => "Waits for the current turn".into(),
        _ => message.state_detail.clone(),
    }
}

fn queue_detail(message: &api::QueuedMessage) -> String {
    let source = match message.source.as_str() {
        "dashboard" => "dashboard",
        "api" => "API",
        "cli" => "CLI",
        "slack" => "Slack",
        "routine" => "routine",
        _ => "",
    };
    let source = if !source.is_empty() && message.kind == "person" { format!(" · {source}") } else { String::new() };
    let order = if message.interrupts() { "sent as soon as Claude stops" } else { "sent one at a time, after the current turn" };
    let ago = crate::time::ago_phrase(&message.created_at);
    let parts: Vec<String> = [format!("{}{source}", message.sender()), ago, message_state_text(message), order.to_string()].into_iter().filter(|p| !p.is_empty()).collect();
    parts.join(" · ")
}

impl Focusable for SessionView {
    fn focus_handle(&self, _: &App) -> FocusHandle {
        self.focus_handle.clone()
    }
}

impl Drop for SessionView {
    fn drop(&mut self) {
        if let Some(stop) = self.stop.take() {
            stop.store(true, Ordering::Relaxed);
        }
    }
}

impl Render for SessionView {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let now = Instant::now();
        self.sending.retain(|(_, at)| now.duration_since(*at) < Duration::from_secs(45));
        if self.list_state.is_following_tail() {
            self.unseen = 0;
        }
        self.sync_edges(cx);
        let attention = self.render_attention(cx);
        let bench = self.store.is_none();
        let header = (!bench).then(|| self.render_header(cx));
        let transcript = self.render_transcript(window, cx);
        let lightbox = self.lightbox.as_ref().map(|lightbox| items::lightbox_overlay(lightbox, &self.media, cx.entity().downgrade(), &self.lightbox_focus, window));
        let (mailbox, mailbox_busy) = match &self.store {
            Some(store) => {
                let store = store.read(cx);
                (store.waiting_messages(&self.session_id), store.message_busy.clone())
            }
            None => (Vec::new(), HashSet::new()),
        };
        let troubled = self.store.as_ref().map(|s| s.read(cx).troubled_messages(&self.session_id)).unwrap_or_default();
        let mut mailbox_rows: Vec<AnyElement> = mailbox
            .into_iter()
            .enumerate()
            .map(|(i, message)| {
                let busy = mailbox_busy.contains(&message.id);
                self.mailbox_row(i, message, busy, &theme, cx)
            })
            .collect();
        mailbox_rows.extend(troubled.into_iter().enumerate().map(|(i, message)| {
            let busy = mailbox_busy.contains(&message.id);
            self.troubled_row(i, message, busy, &theme, cx)
        }));
        let composer_focused = self.composer.read(cx).focus_handle(cx).is_focused(window);
        let has_text = !self.composer.read(cx).text().trim().is_empty();
        let working = self.last_session.as_ref().is_some_and(|s| s.working);
        let ended = self.last_session.as_ref().is_some_and(|s| !s.running);
        let composer_hint: SharedString = if ended {
            "Claude has exited. Sending resumes the session.".into()
        } else if working {
            "Claude is working. Messages wait their turn.".into()
        } else {
            self.last_session
                .as_ref()
                .map(|s| if s.model.is_empty() { s.sandbox_name.clone() } else { format!("{} · {}", s.sandbox_name, crate::models::label(&s.model)) })
                .unwrap_or_default()
                .into()
        };
        div()
            .key_context("SessionView")
            .track_focus(&self.focus_handle)
            .on_action(cx.listener(Self::interrupt))
            .on_action(cx.listener(Self::jump_to_latest))
            .on_action(cx.listener(Self::load_earlier))
            .on_action(cx.listener(|this, _: &FocusComposer, window, cx| this.focus_composer(window, cx)))
            .on_action(cx.listener(|this, _: &Answer1, _, cx| this.answer(0, cx)))
            .on_action(cx.listener(|this, _: &Answer2, _, cx| this.answer(1, cx)))
            .on_action(cx.listener(|this, _: &Answer3, _, cx| this.answer(2, cx)))
            .on_action(cx.listener(|this, _: &Answer4, _, cx| this.answer(3, cx)))
            .on_action(cx.listener(|this, _: &Answer5, _, cx| this.answer(4, cx)))
            .on_action(cx.listener(|this, _: &Answer6, _, cx| this.answer(5, cx)))
            .on_action(cx.listener(|this, _: &Answer7, _, cx| this.answer(6, cx)))
            .on_action(cx.listener(|this, _: &Answer8, _, cx| this.answer(7, cx)))
            .on_action(cx.listener(|this, _: &Answer9, _, cx| this.answer(8, cx)))
            .on_action(cx.listener(|this, _: &CancelPrompt, _, cx| {
                if this.prompt.is_some() {
                    this.send_keys(vec!["Escape".into()], None, cx)
                }
            }))
            .on_action(cx.listener(|this, _: &PageUp, window, cx| this.page(-1., window, cx)))
            .on_action(cx.listener(|this, _: &PageDown, window, cx| this.page(1., window, cx)))
            .on_action(cx.listener(|this, _: &ScrollTop, _, cx| {
                this.list_state.scroll_to(gpui::ListOffset { item_ix: 0, offset_in_item: px(0.) });
                cx.notify();
            }))
            .on_action(cx.listener(|this, _: &ScrollBottom, window, cx| this.jump_to_latest(&JumpToLatest, window, cx)))
            .size_full()
            .relative()
            .flex()
            .flex_col()
            .bg(theme.app)
            .children(header)
            .child(transcript)
            .when_some(attention, |d, card| d.child(div().flex_none().flex().justify_center().px_6().pb_2().child(card)))
            .when(!bench, |d| {
                d.child(
                    div()
                        .flex_none()
                        .flex()
                        .justify_center()
                        .px_6()
                        .pb_4()
                        .child(
                            div()
                                .w_full()
                                .max_w(px(760.))
                                .flex()
                                .flex_col()
                                .gap_1p5()
                                .children(mailbox_rows)
                                .child(
                                    div()
                                        .w_full()
                                        .rounded(px(12.))
                                        .border_1()
                                        .border_color(if composer_focused { theme.focus_ring } else { theme.border_strong })
                                        .bg(theme.surface)
                                        .shadow_xs()
                                        .px_3p5()
                                        .pt_3()
                                        .pb_2p5()
                                        .flex()
                                        .flex_col()
                                        .gap_2()
                                        .child(
                                            div()
                                                .min_h(px(40.))
                                                .text_size(px(14.))
                                                .line_height(px(20.))
                                                .text_color(theme.text)
                                                .child(self.composer.clone()),
                                        )
                                        .child(
                                            div()
                                                .flex()
                                                .items_center()
                                                .gap_2()
                                                .text_size(px(12.))
                                                .text_color(theme.faint)
                                                .child(div().flex_1().min_w_0().truncate().child(composer_hint))
                                                .child(
                                                    div()
                                                        .id("send")
                                                        .flex_none()
                                                        .size(px(26.))
                                                        .rounded(px(7.))
                                                        .flex()
                                                        .items_center()
                                                        .justify_center()
                                                        .bg(if has_text { theme.accent } else { theme.field })
                                                        .when(has_text, |d| d.cursor_pointer().hover(|s| s.opacity(0.85)))
                                                        .child(ui::icon(Icon::ArrowUp, 14., if has_text { theme.accent_text } else { theme.faint }))
                                                        .on_click(cx.listener(|this, _, window, cx| this.submit(window, cx))),
                                                ),
                                        ),
                                ),
                        ),
                )
            })
            .children(lightbox)
            .on_mouse_down(MouseButton::Left, |_, _, _| {})
    }
}

#[cfg(test)]
mod secret_tests {
    use super::secret_problem;

    #[test]
    fn checks_the_name_and_value_like_the_server() {
        assert_eq!(secret_problem("OPENAI_API_KEY", "sk"), None);
        assert!(secret_problem("", "sk").is_some());
        assert!(secret_problem("1KEY", "sk").is_some());
        assert!(secret_problem("MY-KEY", "sk").is_some());
        assert!(secret_problem("KEY", "  ").is_some());
    }
}
