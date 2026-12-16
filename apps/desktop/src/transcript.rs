use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use futures::StreamExt;
use futures::channel::mpsc;
use gpui::{
    AnyElement, App, ClipboardItem, Context, Entity, FocusHandle, Focusable, FollowMode, FontStyle,
    FontWeight, HighlightStyle, ListAlignment, ListState, MouseButton,
    SharedString, StrikethroughStyle, Subscription, Task, UnderlineStyle, Window, actions, relative,
    div, list, prelude::*, px,
};
use serde_json::json;

use crate::api::{self, AppRequest, Client, LoginRequest, SecretRequest, Session, SessionEvent, SessionPrompt};
use crate::input::{InputEvent, TextInput};
use crate::markdown::{self, Block, Span, TextKind};
use crate::selectable::SelectableText;
use crate::store::{Store, StoreEvent};
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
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

pub struct ToolResult {
    text: SharedString,
    error: bool,
    lines: usize,
}

pub enum Item {
    User {
        text: SharedString,
        from: Option<SharedString>,
        images: usize,
    },
    Assistant {
        raw: SharedString,
        blocks: Vec<Block>,
    },
    Tools {
        entries: Vec<ToolEntry>,
        expanded: bool,
    },
    Notice {
        text: SharedString,
    },
}

pub struct ToolEntry {
    kind: Icon,
    name: SharedString,
    summary: SharedString,
    input: SharedString,
    result: Option<ToolResult>,
    expanded: bool,
}

struct Queued {
    text: SharedString,
}

enum Feed {
    Events(Vec<SessionEvent>),
    Ready,
    Earlier,
    Down(String),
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
    earlier: bool,
    tail: usize,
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
        let list_state = ListState::new(0, ListAlignment::Top, px(600.));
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
            earlier: false,
            tail: 300,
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
                }
                Feed::Earlier => self.earlier = true,
                Feed::Down(message) => {
                    self.state = StreamState::Reconnecting(if message.is_empty() { "Reconnecting…".into() } else { message })
                }
            }
        }
        if !events.is_empty() {
            self.ingest(events, cx);
        }
        cx.notify();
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
                    self.queue.push(Queued { text: event.text.clone().into() });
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
            self.list_state.splice(before..before, after - before);
            if !self.list_state.is_following_tail() && self.state == StreamState::Live {
                self.unseen += after - before;
            }
        }
        changed.sort_unstable();
        changed.dedup();
        for index in changed.into_iter().filter(|i| *i < before) {
            self.list_state.remeasure_items(index..index + 1);
        }
        cx.notify();
    }

    fn rebuild(&mut self) {
        let events = std::mem::take(&mut self.events);
        self.items.clear();
        self.item_ids.clear();
        self.tools.clear();
        for event in &events {
            self.push_event(event);
        }
        self.events = events;
        self.list_state.reset(self.items.len());
    }

    fn push_event(&mut self, event: &SessionEvent) -> Option<usize> {
        match event.kind.as_str() {
            "user" => {
                if event.text.trim().is_empty() && event.images.is_empty() {
                    return None;
                }
                let from = event.from.as_ref().and_then(|f| {
                    let label = match f.kind.as_str() {
                        "routine" => format!("Routine {}", f.routine),
                        "peer" | "session" => format!("From {}", if f.sender.is_empty() { "another session" } else { &f.sender }),
                        "slack" => format!("Slack · {}", f.sender),
                        "api" => "From the API".to_string(),
                        _ => return None,
                    };
                    Some(SharedString::from(label))
                });
                self.add(event, Item::User { text: event.text.trim().to_string().into(), from, images: event.images.len() });
                None
            }
            "assistant" => {
                if event.text.trim().is_empty() {
                    return None;
                }
                let blocks = markdown::parse(&event.text);
                self.add(event, Item::Assistant { raw: event.text.clone().into(), blocks });
                None
            }
            "tool_use" => {
                let (name, summary) = describe_tool(&event.tool, &event.input);
                let entry = ToolEntry { kind: tool_icon(&event.tool), name, summary, input: pretty_input(&event.input).into(), result: None, expanded: false };
                let (index, position, changed) = self.push_tool(event, entry);
                if !event.tool_use_id.is_empty() {
                    self.tools.insert(event.tool_use_id.clone(), (index, position));
                }
                changed
            }
            "tool_result" => {
                let result = tool_result(event);
                if let Some(&(index, position)) = self.tools.get(&event.tool_use_id) {
                    if let Some(Item::Tools { entries, .. }) = self.items.get_mut(index) {
                        if let Some(entry) = entries.get_mut(position) {
                            entry.result = Some(result);
                            return Some(index);
                        }
                    }
                }
                let entry = ToolEntry { kind: Icon::Wrench, name: "Result".into(), summary: first_line(&event.text).into(), input: SharedString::default(), result: Some(result), expanded: false };
                self.push_tool(event, entry).2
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
        self.tail = 2000;
        self.earlier = false;
        self.seen.clear();
        self.events.clear();
        self.items.clear();
        self.item_ids.clear();
        self.tools.clear();
        self.queue.clear();
        self.list_state.reset(0);
        self.state = StreamState::Loading;
        self.connect(cx);
        cx.notify();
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

    fn toggle_group(&mut self, index: usize, cx: &mut Context<Self>) {
        if let Some(Item::Tools { expanded, .. }) = self.items.get_mut(index) {
            *expanded = !*expanded;
            let opened = *expanded;
            if opened {
                self.hold_rows_in_place();
            }
            self.list_state.remeasure_items(index..index + 1);
            cx.notify();
        }
    }

    fn toggle_entry(&mut self, index: usize, position: usize, cx: &mut Context<Self>) {
        if let Some(Item::Tools { entries, .. }) = self.items.get_mut(index) {
            if let Some(entry) = entries.get_mut(position) {
                entry.expanded = !entry.expanded;
                let opened = entry.expanded;
                if opened {
                    self.hold_rows_in_place();
                }
                self.list_state.remeasure_items(index..index + 1);
                cx.notify();
            }
        }
    }

    fn render_item(&mut self, index: usize, _: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let Some(item) = self.items.get(index) else {
            return div().into_any_element();
        };
        let content = match item {
            Item::User { text, from, images } => render_user(index, text, from.as_ref(), *images, &theme, cx),
            Item::Assistant { raw, blocks } => render_assistant(index, raw, blocks, &theme, cx),
            Item::Tools { entries, expanded } => {
                let view = cx.entity().downgrade();
                render_tools(index, entries, *expanded, &theme, view)
            }
            Item::Notice { text } => div()
                .w_full()
                .flex()
                .justify_center()
                .py_1()
                .text_size(px(12.))
                .text_color(theme.faint)
                .child(text.clone())
                .into_any_element(),
        };
        let gap = match item {
            Item::Tools { .. } | Item::Notice { .. } => 10.,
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
        let send_now = pending && !message.interrupts();
        let (now_id, cancel_id) = (message.id.clone(), message.id.clone());
        div()
            .flex()
            .items_center()
            .gap_2()
            .pl_3()
            .pr_1()
            .min_h(px(32.))
            .rounded(px(10.))
            .bg(theme.user_bg)
            .child(ui::icon(Icon::Clock, 13., theme.faint))
            .child(div().flex_none().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child(label))
            .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.muted).child(message.text.clone()))
            .when_some(from, |d, from| d.child(div().flex_none().max_w(px(180.)).truncate().text_size(px(12.)).text_color(theme.faint).child(from)))
            .when(busy, |d| d.child(div().flex_none().px_2().text_size(px(12.)).text_color(theme.faint).child("…")))
            .when(!busy && send_now, |d| {
                d.child(button(("queued-now", index), "Send now").small().ghost().on_click(cx.listener(move |this, _, _, cx| this.send_now(now_id.clone(), cx))))
            })
            .when(!busy && pending, |d| {
                d.child(button(("queued-cancel", index), "Cancel").small().ghost().on_click(cx.listener(move |this, _, _, cx| this.cancel_queued(cancel_id.clone(), cx))))
            })
            .into_any_element()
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

fn copy_button(id: impl Into<gpui::ElementId>, text: SharedString, theme: &Theme) -> impl IntoElement {
    let hover = theme.hover;
    div()
        .id(id.into())
        .size(px(24.))
        .flex()
        .items_center()
        .justify_center()
        .rounded(px(6.))
        .bg(theme.app)
        .cursor_pointer()
        .hover(move |s| s.bg(hover))
        .child(ui::icon(Icon::Copy, 13., theme.faint))
        .on_click(move |_, _, cx| cx.write_to_clipboard(ClipboardItem::new_string(text.to_string())))
}

fn render_user(index: usize, text: &SharedString, from: Option<&SharedString>, images: usize, theme: &Theme, _: &App) -> AnyElement {
    let group: SharedString = format!("user-{index}").into();
    div()
        .group(group.clone())
        .w_full()
        .flex()
        .flex_col()
        .items_end()
        .gap_1()
        .when_some(from.cloned(), |d, from| d.child(div().pr_2().text_size(px(11.5)).font_weight(FontWeight::MEDIUM).text_color(theme.faint).child(from)))
        .child(
            div()
                .flex()
                .items_start()
                .gap_1p5()
                .max_w(relative(0.85))
                .child(div().pt_1().invisible().group_hover(group, |s| s.visible()).child(copy_button(("copy-user", index), text.clone(), theme)))
                .child(
                    div()
                        .min_w_0()
                        .rounded(px(12.))
                        .bg(theme.user_bg)
                        .px_4()
                        .py_2()
                        .flex()
                        .flex_col()
                        .gap_1()
                        .child(div().text_size(px(14.)).line_height(px(21.)).text_color(theme.text).child(SelectableText::plain((index, 0, 0), text.clone(), highlight(Span::Link, theme), theme.accent_soft)))
                        .when(images > 0, |d| d.child(ui::chip(format!("{images} image{}", if images == 1 { "" } else { "s" }), theme.muted))),
                ),
        )
        .into_any_element()
}

fn highlight(span: Span, theme: &Theme) -> HighlightStyle {
    match span {
        Span::Bold => HighlightStyle { font_weight: Some(FontWeight::SEMIBOLD), ..Default::default() },
        Span::Italic => HighlightStyle { font_style: Some(FontStyle::Italic), ..Default::default() },
        Span::Code => HighlightStyle { background_color: Some(theme.code_bg), color: Some(theme.text), ..Default::default() },
        Span::Strike => HighlightStyle { strikethrough: Some(StrikethroughStyle { thickness: px(1.), color: None }), ..Default::default() },
        Span::Link => HighlightStyle {
            color: Some(theme.link),
            underline: Some(UnderlineStyle { thickness: px(1.), color: Some(theme.link.opacity(0.4)), wavy: false }),
            ..Default::default()
        },
    }
}

fn render_assistant(index: usize, raw: &SharedString, blocks: &[Block], theme: &Theme, _: &App) -> AnyElement {
    let group: SharedString = format!("assistant-{index}").into();
    let mut column = div().group(group.clone()).relative().w_full().flex().flex_col().gap_2().text_color(theme.text);
    for (block_ix, block) in blocks.iter().enumerate() {
        column = column.child(render_block(index, block_ix, block, theme));
    }
    column
        .child(
            div()
                .absolute()
                .top(px(-16.))
                .right_0()
                .invisible()
                .group_hover(group, |s| s.visible())
                .child(copy_button(("copy-assistant", index), raw.clone(), theme)),
        )
        .into_any_element()
}

pub(crate) fn render_block(index: usize, block_ix: usize, block: &Block, theme: &Theme) -> AnyElement {
    match block {
        Block::Text { kind, text, spans, links } => {
            let highlights: Vec<_> = spans.iter().map(|(range, span)| (range.clone(), highlight(*span, theme))).collect();
            let body = SelectableText::new((index, block_ix, 0), text.clone(), highlights, links.clone(), theme.accent_soft).into_any_element();
            match kind {
                TextKind::Paragraph => div().text_size(px(14.)).line_height(px(22.)).child(body).into_any_element(),
                TextKind::Heading(level) => {
                    let size = match level {
                        1 => 20.,
                        2 => 17.,
                        _ => 15.,
                    };
                    div().pt_1().text_size(px(size)).line_height(px(size * 1.45)).font_weight(FontWeight::SEMIBOLD).child(body).into_any_element()
                }
                TextKind::Quote => div()
                    .pl_3()
                    .border_l_2()
                    .border_color(theme.border_strong)
                    .text_color(theme.muted)
                    .text_size(px(14.))
                    .line_height(px(22.))
                    .child(body)
                    .into_any_element(),
                TextKind::Item { depth, marker } => div()
                    .flex()
                    .pl(px(4. + *depth as f32 * 18.))
                    .text_size(px(14.))
                    .line_height(px(22.))
                    .child(div().flex_none().w(px(18.)).text_color(theme.faint).child(marker.clone()))
                    .child(div().flex_1().min_w_0().child(body))
                    .into_any_element(),
            }
        }
        Block::Code { lang, text } => {
            let group: SharedString = format!("code-{index}-{block_ix}").into();
            div()
                .group(group.clone())
                .relative()
                .w_full()
                .rounded(px(10.))
                .bg(theme.code_bg)
                .border_1()
                .border_color(theme.border)
                .px_3p5()
                .py_2p5()
                .font_family(MONO_FONT)
                .text_size(px(12.))
                .line_height(px(18.))
                .text_color(theme.text)
                .child(SelectableText::plain((index, block_ix, 0), text.clone(), highlight(Span::Link, theme), theme.accent_soft))
                .child(
                    div()
                        .absolute()
                        .top(px(4.))
                        .right(px(4.))
                        .flex()
                        .items_center()
                        .gap_1()
                        .invisible()
                        .group_hover(group, |s| s.visible())
                        .when(!lang.is_empty(), |d| d.child(div().text_size(px(10.5)).text_color(theme.faint).child(lang.clone())))
                        .child(copy_button(("copy-code", index * 1000 + block_ix), text.clone(), theme)),
                )
                .into_any_element()
        }
        Block::Rule => div().h(px(1.)).w_full().bg(theme.border).into_any_element(),
    }
}

fn tool_tally(entries: &[ToolEntry]) -> String {
    let mut counts: Vec<(Icon, usize)> = Vec::new();
    for entry in entries {
        match counts.iter_mut().find(|(k, _)| *k == entry.kind) {
            Some((_, n)) => *n += 1,
            None => counts.push((entry.kind, 1)),
        }
    }
    let parts: Vec<String> = counts
        .into_iter()
        .map(|(kind, n)| {
            let plural = |one: &str, many: &str| if n == 1 { format!("{n} {one}") } else { format!("{n} {many}") };
            match kind {
                Icon::Terminal => format!("ran {}", plural("command", "commands")),
                Icon::FileText => format!("read {}", plural("file", "files")),
                Icon::FilePen => format!("edited {}", plural("file", "files")),
                Icon::Search => format!("searched {}", if n == 1 { "once".to_string() } else { format!("{n} times") }),
                Icon::Globe => format!("fetched {}", plural("page", "pages")),
                Icon::Bot => format!("started {}", plural("agent", "agents")),
                Icon::Monitor => format!("took {}", plural("screenshot", "screenshots")),
                Icon::ListChecks => "updated the plan".to_string(),
                Icon::Help => "asked you".to_string(),
                _ => format!("used {}", plural("tool", "tools")),
            }
        })
        .collect();
    let mut text = parts.join(", ");
    if let Some(first) = text.get(0..1) {
        text = first.to_uppercase() + &text[1..];
    }
    text
}

fn tool_status(result: Option<&ToolResult>, theme: &Theme) -> Option<AnyElement> {
    match result {
        None => Some(ui::dot(theme.link).into_any_element()),
        Some(r) if r.error => Some(ui::icon(Icon::X, 12., theme.danger).into_any_element()),
        Some(_) => None,
    }
}

fn render_tools(index: usize, entries: &[ToolEntry], expanded: bool, theme: &Theme, view: gpui::WeakEntity<SessionView>) -> AnyElement {
    if entries.len() == 1 {
        let view = view.clone();
        return render_tool(index, 0, &entries[0], theme, move |_, _, cx| {
            view.update(cx, |this, cx| this.toggle_entry(index, 0, cx)).ok();
        });
    }
    let running = entries.iter().any(|e| e.result.is_none());
    let failed = entries.iter().filter(|e| e.result.as_ref().is_some_and(|r| r.error)).count();
    let toggle_view = view.clone();
    let header = div()
        .id(("tool-group", index))
        .flex()
        .items_center()
        .gap_2()
        .h(px(26.))
        .px_1p5()
        .rounded(px(6.))
        .cursor_pointer()
        .text_size(px(12.5))
        .text_color(theme.faint)
        .hover(|s| s.bg(theme.hover).text_color(theme.muted))
        .on_click(move |_, _, cx| {
            toggle_view.update(cx, |this, cx| this.toggle_group(index, cx)).ok();
        })
        .child(ui::icon(if expanded { Icon::ChevronDown } else { Icon::ChevronRight }, 12., theme.faint))
        .child(div().flex_none().child(format!("{} tool calls", entries.len())))
        .child(div().flex_1().min_w_0().truncate().child(tool_tally(entries)))
        .when(failed > 0, |d| d.child(div().flex_none().text_color(theme.danger).child(format!("{failed} failed"))))
        .when(running, |d| d.child(ui::dot(theme.link)));
    if !expanded {
        return header.into_any_element();
    }
    let mut list = div().ml_3().pl_2().border_l_1().border_color(theme.border).flex().flex_col();
    for (position, entry) in entries.iter().enumerate() {
        let view = view.clone();
        list = list.child(render_tool(index, position, entry, theme, move |_, _, cx| {
            view.update(cx, |this, cx| this.toggle_entry(index, position, cx)).ok();
        }));
    }
    div().flex().flex_col().gap_0p5().child(header).child(list).into_any_element()
}

fn render_tool(index: usize, position: usize, entry: &ToolEntry, theme: &Theme, on_toggle: impl Fn(&gpui::ClickEvent, &mut Window, &mut App) + 'static) -> AnyElement {
    let header = div()
        .id(("tool", index * 4096 + position))
        .flex()
        .items_center()
        .gap_2()
        .h(px(26.))
        .px_1p5()
        .rounded(px(6.))
        .cursor_pointer()
        .hover(|s| s.bg(theme.hover))
        .on_click(on_toggle)
        .child(ui::icon(entry.kind, 13., theme.faint))
        .child(div().flex_none().text_size(px(12.5)).text_color(theme.muted).child(entry.name.clone()))
        .child(div().flex_1().min_w_0().font_family(MONO_FONT).text_size(px(11.5)).text_color(theme.faint).truncate().child(entry.summary.clone()))
        .children(tool_status(entry.result.as_ref(), theme));
    if !entry.expanded {
        return header.into_any_element();
    }
    let mut body = div().ml(px(26.)).mt_1().mb_2().flex().flex_col().gap_2();
    if !entry.input.is_empty() {
        body = body.child(code_panel((index, 10_000 + position, 0), clip(&entry.input, 40), theme, theme.muted));
    }
    if let Some(result) = &entry.result {
        body = body.child(code_panel((index, 10_000 + position, 1), clip(&result.text, 80), theme, if result.error { theme.danger } else { theme.text }));
        if result.lines > 80 {
            body = body.child(div().text_size(px(11.5)).text_color(theme.faint).child(format!("{} more lines", result.lines - 80)));
        }
    }
    div().flex().flex_col().child(header).child(body).into_any_element()
}

fn code_panel(key: crate::selectable::Key, text: SharedString, theme: &Theme, color: gpui::Hsla) -> impl IntoElement {
    div()
        .w_full()
        .rounded(px(6.))
        .bg(theme.code_bg)
        .border_1()
        .border_color(theme.border)
        .px_3()
        .py_2()
        .font_family(MONO_FONT)
        .text_size(px(11.5))
        .line_height(px(17.))
        .text_color(color)
        .child(SelectableText::plain(key, text, highlight(Span::Link, theme), theme.accent_soft))
}

fn clip(text: &str, max_lines: usize) -> SharedString {
    let mut out = String::new();
    for (i, line) in text.lines().enumerate() {
        if i >= max_lines {
            break;
        }
        if i > 0 {
            out.push('\n');
        }
        if line.len() > 400 {
            let mut end = 400;
            while !line.is_char_boundary(end) {
                end -= 1;
            }
            out.push_str(&line[..end]);
            out.push('…');
        } else {
            out.push_str(line);
        }
    }
    out.into()
}

fn first_line(text: &str) -> String {
    text.lines().find(|l| !l.trim().is_empty()).unwrap_or("").chars().take(200).collect()
}

fn tool_result(event: &SessionEvent) -> ToolResult {
    let mut text = event.text.trim_end().to_string();
    if text.is_empty() && !event.images.is_empty() {
        text = format!("{} image{}", event.images.len(), if event.images.len() == 1 { "" } else { "s" });
    }
    let lines = text.lines().count();
    ToolResult { text: text.into(), error: event.is_error, lines }
}

fn pretty_input(input: &str) -> String {
    match serde_json::from_str::<serde_json::Value>(input) {
        Ok(serde_json::Value::Object(map)) if map.len() == 1 => match map.values().next() {
            Some(serde_json::Value::String(s)) => s.clone(),
            _ => serde_json::to_string_pretty(&map).unwrap_or_default(),
        },
        Ok(serde_json::Value::Object(map)) => {
            let mut out = String::new();
            for (key, value) in map {
                let shown = match value {
                    serde_json::Value::String(s) => s,
                    other => other.to_string(),
                };
                if !out.is_empty() {
                    out.push('\n');
                }
                out.push_str(&format!("{key}: {shown}"));
            }
            out
        }
        Ok(other) => other.to_string(),
        Err(_) => input.to_string(),
    }
}

fn tool_icon(tool: &str) -> Icon {
    if tool.to_lowercase().contains("screenshot") {
        return Icon::Monitor;
    }
    if tool.ends_with("__request_login") {
        return Icon::Key;
    }
    match tool {
        "Bash" | "BashOutput" | "KillShell" => Icon::Terminal,
        "Edit" | "MultiEdit" | "NotebookEdit" | "Write" => Icon::FilePen,
        "Read" => Icon::FileText,
        "Grep" | "Glob" | "LS" | "ToolSearch" => Icon::Search,
        "TodoWrite" => Icon::ListChecks,
        "AskUserQuestion" => Icon::Help,
        "Task" | "Agent" => Icon::Bot,
        "WebFetch" | "WebSearch" => Icon::Globe,
        "SendMessage" => Icon::Message,
        _ => Icon::Wrench,
    }
}

pub fn describe_tool(tool: &str, input: &str) -> (SharedString, SharedString) {
    let value: serde_json::Value = serde_json::from_str(input).unwrap_or_default();
    let field = |keys: &[&str]| -> String {
        keys.iter()
            .find_map(|k| value.get(*k).and_then(|v| v.as_str()).map(String::from))
            .unwrap_or_default()
    };
    let (name, summary) = if let Some(rest) = tool.strip_prefix("mcp__") {
        let mut parts = rest.splitn(2, "__");
        let server = parts.next().unwrap_or_default().replace("plugin_", "").replace('_', " ");
        let action = parts.next().unwrap_or(rest).replace('_', " ");
        let detail = field(&["site", "url", "command", "prompt", "name", "text", "message", "sandbox", "query"]);
        (format!("{action}"), if detail.is_empty() { server } else { detail })
    } else {
        let summary = match tool {
            "Bash" | "BashOutput" => field(&["command", "bash_id"]),
            "Read" | "Write" | "Edit" | "MultiEdit" | "NotebookEdit" => field(&["file_path", "notebook_path"]),
            "Grep" | "Glob" => field(&["pattern"]),
            "WebFetch" => field(&["url"]),
            "WebSearch" => field(&["query"]),
            "Task" | "Agent" => field(&["description", "prompt"]),
            "TodoWrite" => "Updated the plan".into(),
            "AskUserQuestion" => value
                .get("questions")
                .and_then(|q| q.get(0))
                .and_then(|q| q.get("question"))
                .and_then(|q| q.as_str())
                .unwrap_or_default()
                .to_string(),
            _ => field(&["command", "file_path", "path", "url", "description", "prompt", "query"]),
        };
        (tool.to_string(), summary)
    };
    let summary = summary.lines().next().unwrap_or_default().chars().take(240).collect::<String>();
    (name.into(), summary.into())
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
        let loading = self.state == StreamState::Loading && self.items.is_empty();
        let reconnecting = match &self.state {
            StreamState::Reconnecting(message) => Some(message.clone()),
            _ => None,
        };
        let attention = self.render_attention(cx);
        let bench = self.store.is_none();
        let header = (!bench).then(|| self.render_header(cx));
        let transcript = div()
            .key_context("Transcript")
            .on_mouse_down(
                MouseButton::Left,
                cx.listener(|this, _, window, cx| {
                    if crate::selectable::has_selection() && !this.focus_handle.is_focused(window) {
                        this.focus_handle.focus(window, cx);
                    }
                }),
            )
            .relative()
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .when(self.earlier, |d| {
                d.child(
                    div().flex_none().flex().justify_center().py_1().child(
                        button("load-earlier", "Load earlier messages").small().ghost().on_click(cx.listener(|this, _, window, cx| this.load_earlier(&LoadEarlier, window, cx))),
                    ),
                )
            })
            .child(if loading {
                div()
                    .flex_1()
                    .flex()
                    .items_center()
                    .justify_center()
                    .text_size(px(13.))
                    .text_color(theme.faint)
                    .child("Loading the transcript…")
                    .into_any_element()
            } else if self.items.is_empty() {
                ui::empty_state("Nothing here yet", "Claude's replies and tool calls appear here as they happen.", None, cx).into_any_element()
            } else {
                list(self.list_state.clone(), cx.processor(|this, index, window, cx| this.render_item(index, window, cx)))
                    .flex_1()
                    .size_full()
                    .pb_4()
                    .into_any_element()
            })
            .when(self.unseen > 0, |d| {
                d.child(
                    div().absolute().bottom_3().w_full().flex().justify_center().child(
                        button("jump-latest", format!("{} new · Jump to latest", self.unseen))
                            .primary()
                            .small()
                            .on_click(cx.listener(|this, _, window, cx| this.jump_to_latest(&JumpToLatest, window, cx))),
                    ),
                )
            });
        let (mailbox, mailbox_busy) = match &self.store {
            Some(store) => {
                let store = store.read(cx);
                (store.waiting_messages(&self.session_id), store.message_busy.clone())
            }
            None => (Vec::new(), HashSet::new()),
        };
        let queue: Vec<SharedString> = self
            .queue
            .iter()
            .map(|q| q.text.clone())
            .filter(|t| !t.trim().is_empty())
            .chain(self.sending.iter().map(|(t, _)| t.clone()))
            .filter(|t| !mailbox.iter().any(|m| m.text.trim() == t.trim()))
            .collect();
        let mailbox_rows: Vec<AnyElement> = mailbox
            .into_iter()
            .enumerate()
            .map(|(i, message)| {
                let busy = mailbox_busy.contains(&message.id);
                self.mailbox_row(i, message, busy, &theme, cx)
            })
            .collect();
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
            .flex()
            .flex_col()
            .bg(theme.app)
            .children(header)
            .when_some(reconnecting, |d, message| {
                d.child(
                    div()
                        .flex_none()
                        .px_5()
                        .py_1()
                        .bg(theme.warning.opacity(0.12))
                        .text_size(px(12.))
                        .text_color(theme.warning)
                        .child(format!("Live updates paused: {message}")),
                )
            })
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
                                .when(!queue.is_empty(), |d| {
                                    d.children(queue.into_iter().take(4).map(|text| {
                                        div()
                                            .flex()
                                            .items_center()
                                            .gap_2()
                                            .px_3()
                                            .py_1p5()
                                            .rounded(px(10.))
                                            .bg(theme.user_bg)
                                            .child(ui::icon(Icon::Clock, 13., theme.faint))
                                            .child(div().flex_none().text_size(px(12.)).font_weight(FontWeight::MEDIUM).text_color(theme.muted).child("Queued"))
                                            .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.muted).child(text))
                                    }))
                                })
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
