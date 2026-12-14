use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use futures::StreamExt;
use futures::channel::mpsc;
use gpui::{
    AnyElement, App, ClipboardItem, Context, Entity, FocusHandle, Focusable, FollowMode, FontStyle,
    FontWeight, HighlightStyle, InteractiveText, ListAlignment, ListState, MouseButton,
    SharedString, StrikethroughStyle, StyledText, Subscription, Task, UnderlineStyle, Window, actions,
    div, list, prelude::*, px,
};
use serde_json::json;

use crate::api::{self, Client, LoginRequest, Session, SessionEvent, SessionPrompt};
use crate::input::{InputEvent, TextInput};
use crate::markdown::{self, Block, Span, TextKind};
use crate::store::Store;
use crate::theme::{ActiveTheme, MONO_FONT, Theme};
use crate::ui::{self, button, kbd};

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
    Tool {
        name: SharedString,
        summary: SharedString,
        input: SharedString,
        result: Option<ToolResult>,
        expanded: bool,
    },
    Notice {
        text: SharedString,
    },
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
    tools: HashMap<String, usize>,
    events: Vec<SessionEvent>,
    queue: Vec<Queued>,
    sending: Vec<(SharedString, Instant)>,
    state: StreamState,
    earlier: bool,
    tail: usize,
    unseen: usize,
    composer: Entity<TextInput>,
    prompt: Option<SessionPrompt>,
    prompt_for: Option<(bool, String)>,
    answering: bool,
    stop: Option<Arc<AtomicBool>>,
    stream_task: Option<Task<()>>,
    prompt_task: Option<Task<()>>,
    last_session: Option<Session>,
    _subscriptions: Vec<Subscription>,
    pub first_ready: Option<Instant>,
}

impl SessionView {
    pub fn new(store: Entity<Store>, sandbox_id: String, session_id: String, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let client = store.read(cx).client.clone();
        let composer = cx.new(|cx| TextInput::new(cx, "Message Claude…").multiline(12));
        let mut subscriptions = vec![cx.subscribe_in(&composer, window, Self::on_composer_event)];
        subscriptions.push(cx.observe(&store, |this, store, cx| this.on_store_changed(store, cx)));
        let mut view = Self::empty(sandbox_id, session_id, composer, cx);
        view.store = Some(store.clone());
        view.client = client;
        view._subscriptions = subscriptions;
        view.last_session = store.read(cx).session(&view.sandbox_id, &view.session_id).cloned();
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

    fn empty(sandbox_id: String, session_id: String, composer: Entity<TextInput>, cx: &mut Context<Self>) -> Self {
        let list_state = ListState::new(0, ListAlignment::Bottom, px(600.));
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
            prompt: None,
            prompt_for: None,
            answering: false,
            stop: None,
            stream_task: None,
            prompt_task: None,
            last_session: None,
            _subscriptions: Vec::new(),
            first_ready: None,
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
                let index = self.items.len();
                if !event.tool_use_id.is_empty() {
                    self.tools.insert(event.tool_use_id.clone(), index);
                }
                self.add(event, Item::Tool { name, summary, input: pretty_input(&event.input).into(), result: None, expanded: false });
                None
            }
            "tool_result" => {
                let result = tool_result(event);
                if let Some(&index) = self.tools.get(&event.tool_use_id) {
                    if let Some(Item::Tool { result: slot, .. }) = self.items.get_mut(index) {
                        *slot = Some(result);
                        return Some(index);
                    }
                }
                self.add(event, Item::Tool { name: "Result".into(), summary: first_line(&event.text).into(), input: SharedString::default(), result: Some(result), expanded: false });
                None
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

    fn toggle_tool(&mut self, index: usize, cx: &mut Context<Self>) {
        if let Some(Item::Tool { expanded, .. }) = self.items.get_mut(index) {
            *expanded = !*expanded;
            self.list_state.remeasure_items(index..index + 1);
            cx.notify();
        }
    }

    fn render_item(&mut self, index: usize, _: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let Some(item) = self.items.get(index) else {
            return div().into_any_element();
        };
        let previous_tool = index > 0 && matches!(self.items.get(index - 1), Some(Item::Tool { .. }));
        let content = match item {
            Item::User { text, from, images } => render_user(index, text, from.as_ref(), *images, &theme, cx),
            Item::Assistant { raw, blocks } => render_assistant(index, raw, blocks, &theme, cx),
            Item::Tool { name, summary, input, result, expanded } => {
                let view = cx.entity().downgrade();
                render_tool(index, name, summary, input, result.as_ref(), *expanded, &theme, move |_, _, cx| {
                    view.update(cx, |this, cx| this.toggle_tool(index, cx)).ok();
                })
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
        let tight = matches!(item, Item::Tool { .. }) && previous_tool;
        div()
            .w_full()
            .flex()
            .justify_center()
            .px_6()
            .pt(px(if tight { 2. } else { 14. }))
            .child(div().w_full().max_w(px(780.)).min_w_0().child(content))
            .into_any_element()
    }

    fn render_header(&self, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let session = self.session(cx).cloned();
        let title: SharedString = session.as_ref().map(|s| s.display_title().to_string()).unwrap_or_else(|| "Session".into()).into();
        let sandbox: SharedString = session.as_ref().map(|s| s.sandbox_name.clone()).unwrap_or_default().into();
        let model: SharedString = session.as_ref().map(|s| s.model.replace("claude-", "")).unwrap_or_default().into();
        let (label, color) = session_status(session.as_ref(), &theme);
        let working = session.as_ref().is_some_and(|s| s.working);
        div()
            .flex_none()
            .h(px(48.))
            .px_5()
            .flex()
            .items_center()
            .gap_3()
            .border_b_1()
            .border_color(theme.border)
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .flex()
                    .flex_col()
                    .child(div().text_size(px(14.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).truncate().child(title))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_1p5()
                            .text_size(px(12.))
                            .text_color(theme.muted)
                            .child(sandbox)
                            .when(!model.is_empty(), |d| d.child("·").child(model)),
                    ),
            )
            .child(ui::chip(label, color))
            .when(working, |d| {
                d.child(button("interrupt", "Interrupt").small().shortcut("secondary-.").on_click(cx.listener(|this, _, window, cx| this.interrupt(&Interrupt, window, cx))))
            })
            .into_any_element()
    }

    fn render_attention(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let theme = *cx.theme();
        let store = self.store.clone()?;
        let session = self.session(cx).cloned()?;
        if let Some(login) = store.read(cx).login_for_session(&session).cloned() {
            return Some(render_login_card(login, store, &theme, cx).into_any_element());
        }
        if !session.waiting {
            return None;
        }
        let card = div()
            .w_full()
            .max_w(px(780.))
            .rounded(px(10.))
            .border_1()
            .border_color(theme.accent.opacity(0.45))
            .bg(theme.surface)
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
            card = card.child(div().text_size(px(12.)).text_color(theme.accent).child("Type your answer in the message box below and press Enter."));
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
                    .gap_2()
                    .px_2()
                    .py_1p5()
                    .rounded(px(6.))
                    .border_1()
                    .border_color(if selected { theme.accent.opacity(0.5) } else { theme.border })
                    .when(!answering, |d| d.cursor_pointer().hover(|s| s.bg(theme.hover)))
                    .child(kbd(&format!("alt-{}", i + 1), cx))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(div().text_size(px(13.)).text_color(theme.text).child(label))
                            .when(!detail.is_empty(), |d| d.child(div().text_size(px(12.)).text_color(theme.muted).child(detail))),
                    )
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

fn session_status(session: Option<&Session>, theme: &Theme) -> (SharedString, gpui::Hsla) {
    match session {
        None => ("Unknown".into(), theme.faint),
        Some(s) if s.needs_you() => ("Needs you".into(), theme.warning),
        Some(s) if s.starting => ("Starting".into(), theme.accent),
        Some(s) if s.working => ("Working".into(), theme.accent),
        Some(s) if s.running => ("Idle".into(), theme.success),
        Some(_) => ("Ended".into(), theme.faint),
    }
}

fn render_login_card(login: LoginRequest, store: Entity<Store>, theme: &Theme, cx: &mut Context<SessionView>) -> impl IntoElement {
    let site: SharedString = login.site.clone().into();
    let reason = login.reason.clone();
    let state = login.state.clone();
    let desktop = store.read(cx).desktop_url(&login.sandbox_name);
    let detail = if !login.failure.is_empty() { login.failure.clone() } else { login.detail.clone() };
    let command = format!("ent signin {}", login.id);
    let (l1, l2, l3) = (login.clone(), login.clone(), login.clone());
    let (s1, s2, s3) = (store.clone(), store.clone(), store.clone());
    div()
        .w_full()
        .max_w(px(780.))
        .rounded(px(10.))
        .border_1()
        .border_color(theme.warning.opacity(0.5))
        .bg(theme.surface)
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
                    d.child(button("login-here", "Sign in on the sandbox desktop").primary().small().on_click(move |_, _, cx| {
                        cx.open_url(&desktop);
                        s1.update(cx, |store, cx| store.answer_login(l1.clone(), "here", cx));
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

fn copy_button(id: impl Into<gpui::ElementId>, text: SharedString, theme: &Theme) -> impl IntoElement {
    div()
        .id(id.into())
        .bg(theme.surface)
        .border_1()
        .border_color(theme.border)
        .px_1p5()
        .h(px(20.))
        .flex()
        .items_center()
        .rounded(px(4.))
        .text_size(px(11.))
        .text_color(theme.faint)
        .cursor_pointer()
        .hover(|s| s.bg(theme.hover).text_color(theme.text))
        .child("Copy")
        .on_click(move |_, _, cx| cx.write_to_clipboard(ClipboardItem::new_string(text.to_string())))
}

fn render_user(index: usize, text: &SharedString, from: Option<&SharedString>, images: usize, theme: &Theme, _: &App) -> AnyElement {
    let group: SharedString = format!("user-{index}").into();
    div()
        .group(group.clone())
        .w_full()
        .rounded(px(10.))
        .bg(theme.user_bg)
        .border_1()
        .border_color(theme.border)
        .px_4()
        .py_2p5()
        .flex()
        .flex_col()
        .gap_1()
        .child(
            div()
                .flex()
                .items_center()
                .h(px(18.))
                .child(div().flex_1().text_size(px(11.5)).font_weight(FontWeight::SEMIBOLD).text_color(theme.muted).child(from.cloned().unwrap_or_else(|| "You".into())))
                .child(div().invisible().group_hover(group, |s| s.visible()).child(copy_button(("copy-user", index), text.clone(), theme))),
        )
        .child(div().text_size(px(13.5)).line_height(px(21.)).text_color(theme.text).child(text.clone()))
        .when(images > 0, |d| d.child(ui::chip(format!("{images} image{}", if images == 1 { "" } else { "s" }), theme.accent)))
        .into_any_element()
}

fn highlight(span: Span, theme: &Theme) -> HighlightStyle {
    match span {
        Span::Bold => HighlightStyle { font_weight: Some(FontWeight::SEMIBOLD), ..Default::default() },
        Span::Italic => HighlightStyle { font_style: Some(FontStyle::Italic), ..Default::default() },
        Span::Code => HighlightStyle { background_color: Some(theme.code_bg), color: Some(theme.text), ..Default::default() },
        Span::Strike => HighlightStyle { strikethrough: Some(StrikethroughStyle { thickness: px(1.), color: None }), ..Default::default() },
        Span::Link => HighlightStyle {
            color: Some(theme.accent),
            underline: Some(UnderlineStyle { thickness: px(1.), color: Some(theme.accent.opacity(0.4)), wavy: false }),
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

fn render_block(index: usize, block_ix: usize, block: &Block, theme: &Theme) -> AnyElement {
    match block {
        Block::Text { kind, text, spans, links } => {
            let highlights: Vec<_> = spans.iter().map(|(range, span)| (range.clone(), highlight(*span, theme))).collect();
            let styled = StyledText::new(text.clone()).with_highlights(highlights);
            let body: AnyElement = if links.is_empty() {
                styled.into_any_element()
            } else {
                let ranges: Vec<_> = links.iter().map(|(r, _)| r.clone()).collect();
                let urls: Vec<String> = links.iter().map(|(_, u)| u.clone()).collect();
                InteractiveText::new(("md-link", index * 1000 + block_ix), styled)
                    .on_click(ranges, move |i, _, cx| {
                        if let Some(url) = urls.get(i) {
                            cx.open_url(url);
                        }
                    })
                    .into_any_element()
            };
            match kind {
                TextKind::Paragraph => div().text_size(px(13.5)).line_height(px(22.)).child(body).into_any_element(),
                TextKind::Heading(level) => {
                    let size = match level {
                        1 => 18.,
                        2 => 16.,
                        _ => 14.,
                    };
                    div().pt_1().text_size(px(size)).line_height(px(size * 1.45)).font_weight(FontWeight::SEMIBOLD).child(body).into_any_element()
                }
                TextKind::Quote => div()
                    .pl_3()
                    .border_l_2()
                    .border_color(theme.border_strong)
                    .text_color(theme.muted)
                    .text_size(px(13.5))
                    .line_height(px(22.))
                    .child(body)
                    .into_any_element(),
                TextKind::Item { depth, marker } => div()
                    .flex()
                    .pl(px(4. + *depth as f32 * 18.))
                    .text_size(px(13.5))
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
                .rounded(px(8.))
                .bg(theme.code_bg)
                .border_1()
                .border_color(theme.border)
                .px_3()
                .py_2()
                .font_family(MONO_FONT)
                .text_size(px(12.))
                .line_height(px(18.))
                .text_color(theme.text)
                .child(text.clone())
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

#[allow(clippy::too_many_arguments)]
fn render_tool(
    index: usize,
    name: &SharedString,
    summary: &SharedString,
    input: &SharedString,
    result: Option<&ToolResult>,
    expanded: bool,
    theme: &Theme,
    on_toggle: impl Fn(&gpui::ClickEvent, &mut Window, &mut App) + 'static,
) -> AnyElement {
    let (mark, color) = match result {
        None => ("○", theme.faint),
        Some(r) if r.error => ("✕", theme.danger),
        Some(_) => ("✓", theme.success),
    };
    let header = div()
        .id(("tool", index))
        .flex()
        .items_center()
        .gap_2()
        .h(px(26.))
        .px_2()
        .rounded(px(6.))
        .cursor_pointer()
        .hover(|s| s.bg(theme.hover))
        .on_click(on_toggle)
        .child(div().flex_none().w(px(12.)).text_size(px(11.)).text_color(color).child(mark))
        .child(div().flex_none().text_size(px(12.5)).font_weight(FontWeight::MEDIUM).text_color(theme.text).child(name.clone()))
        .child(div().flex_1().min_w_0().font_family(MONO_FONT).text_size(px(11.5)).text_color(theme.muted).truncate().child(summary.clone()))
        .child(div().flex_none().text_size(px(10.)).text_color(theme.faint).child(if expanded { "▾" } else { "▸" }));
    if !expanded {
        return header.into_any_element();
    }
    let mut body = div().ml(px(26.)).mt_1().mb_1().flex().flex_col().gap_2();
    if !input.is_empty() {
        body = body.child(code_panel(clip(input, 40), theme, theme.muted));
    }
    if let Some(result) = result {
        let shown = clip(&result.text, 80);
        body = body.child(code_panel(shown, theme, if result.error { theme.danger } else { theme.text }));
        if result.lines > 80 {
            body = body.child(div().text_size(px(11.5)).text_color(theme.faint).child(format!("{} more lines", result.lines - 80)));
        }
    }
    div().flex().flex_col().child(header).child(body).into_any_element()
}

fn code_panel(text: SharedString, theme: &Theme, color: gpui::Hsla) -> impl IntoElement {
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
        .child(text)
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
        let queue: Vec<SharedString> = self
            .queue
            .iter()
            .map(|q| q.text.clone())
            .filter(|t| !t.trim().is_empty())
            .chain(self.sending.iter().map(|(t, _)| t.clone()))
            .collect();
        let composer_focused = self.composer.read(cx).focus_handle(cx).is_focused(window);
        let working = self.last_session.as_ref().is_some_and(|s| s.working);
        let ended = self.last_session.as_ref().is_some_and(|s| !s.running);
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
                                .max_w(px(780.))
                                .flex()
                                .flex_col()
                                .gap_1p5()
                                .when(!queue.is_empty(), |d| {
                                    d.children(queue.into_iter().take(4).map(|text| {
                                        div()
                                            .flex()
                                            .items_center()
                                            .gap_2()
                                            .px_3()
                                            .py_1()
                                            .rounded(px(6.))
                                            .bg(theme.surface)
                                            .border_1()
                                            .border_color(theme.border)
                                            .child(ui::chip("Queued", theme.accent))
                                            .child(div().flex_1().min_w_0().truncate().text_size(px(12.5)).text_color(theme.muted).child(text))
                                    }))
                                })
                                .child(
                                    div()
                                        .w_full()
                                        .rounded(px(10.))
                                        .border_1()
                                        .border_color(if composer_focused { theme.focus_ring } else { theme.border_strong })
                                        .bg(theme.surface)
                                        .px_3()
                                        .pt_2p5()
                                        .pb_2()
                                        .flex()
                                        .flex_col()
                                        .gap_2()
                                        .child(div().text_size(px(13.5)).line_height(px(20.)).text_color(theme.text).child(self.composer.clone()))
                                        .child(
                                            div()
                                                .flex()
                                                .items_center()
                                                .gap_3()
                                                .text_size(px(11.5))
                                                .text_color(theme.faint)
                                                .child(if ended {
                                                    "Claude has exited. Sending resumes the session."
                                                } else if working {
                                                    "Claude is working. Messages wait their turn."
                                                } else {
                                                    "Enter to send · Shift+Enter for a new line"
                                                })
                                                .child(div().flex_1())
                                                .child(button("send", "Send").primary().small().on_click(cx.listener(|this, _, window, cx| this.submit(window, cx)))),
                                        ),
                                ),
                        ),
                )
            })
            .on_mouse_down(MouseButton::Left, |_, _, _| {})
    }
}
