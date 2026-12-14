use std::cell::RefCell;
use std::rc::Rc;
use std::time::{Duration, Instant};

use gpui::{
    App, AppContext as _, Bounds, Context, Entity, Window, WindowBounds, WindowOptions, div, prelude::*, px,
    size,
};

use crate::api::SessionEvent;
use crate::theme::Theme;
use crate::transcript::SessionView;

pub struct BenchArgs {
    events: Option<String>,
    copies: usize,
    seconds: f32,
    speed: f32,
    dark: bool,
    synthetic: usize,
}

pub fn from_args(args: &[String]) -> Option<BenchArgs> {
    if !args.iter().any(|a| a == "--bench-scroll") {
        return None;
    }
    let value = |flag: &str| args.iter().position(|a| a == flag).and_then(|i| args.get(i + 1)).cloned();
    Some(BenchArgs {
        events: value("--events"),
        copies: value("--copies").and_then(|v| v.parse().ok()).unwrap_or(1),
        seconds: value("--seconds").and_then(|v| v.parse().ok()).unwrap_or(10.),
        speed: value("--speed").and_then(|v| v.parse().ok()).unwrap_or(48.),
        dark: !args.iter().any(|a| a == "--light"),
        synthetic: value("--synthetic").and_then(|v| v.parse().ok()).unwrap_or(6000),
    })
}

fn load_events(path: &str, copies: usize) -> Vec<SessionEvent> {
    let text = std::fs::read_to_string(path).unwrap_or_default();
    let base: Vec<SessionEvent> = text
        .lines()
        .filter_map(|line| line.strip_prefix("data: ").or_else(|| line.strip_prefix("data:")).or(Some(line)))
        .filter_map(|data| serde_json::from_str::<SessionEvent>(data).ok())
        .filter(|e| !e.kind.is_empty())
        .collect();
    let mut out = Vec::with_capacity(base.len() * copies);
    for copy in 0..copies.max(1) {
        for event in &base {
            let mut event = event.clone();
            event.id = format!("{copy}:{}", event.id);
            if !event.tool_use_id.is_empty() {
                event.tool_use_id = format!("{copy}:{}", event.tool_use_id);
            }
            out.push(event);
        }
    }
    out
}

fn synthetic(count: usize) -> Vec<SessionEvent> {
    let paragraphs = [
        "I'll start by reading the relevant files, then make the change and run the tests.",
        "The **store** keeps a `Vec<Session>` sorted by update time. Each live event touches one entry, so the sidebar only re-renders the rows that changed. See [the docs](https://example.com/docs) for details.",
        "Here is the plan:\n\n1. Parse the transcript lines once.\n2. Cache the markdown blocks per message.\n3. Render only visible rows.\n\n- Fast scrolling\n- Low memory\n- No jank",
        "```rust\nfn main() {\n    let items: Vec<u32> = (0..10).collect();\n    for item in items {\n        println!(\"{item}\");\n    }\n}\n```\n\nThat compiles and prints ten numbers.",
        "## Results\n\n| Metric | Before | After |\n|---|---|---|\n| p50 | 12 ms | 4 ms |\n| p99 | 40 ms | 9 ms |\n\n> Measured on the same machine, release build.",
    ];
    let mut events = Vec::with_capacity(count);
    for i in 0..count {
        let id = format!("synthetic-{i}");
        let event = match i % 6 {
            0 => SessionEvent { id, kind: "user".into(), text: format!("Please look at issue #{i} and fix the flaky test."), ..Default::default() },
            1 | 4 => SessionEvent { id, kind: "assistant".into(), text: paragraphs[i % paragraphs.len()].into(), ..Default::default() },
            2 => SessionEvent {
                id,
                kind: "tool_use".into(),
                tool: "Bash".into(),
                tool_use_id: format!("tool-{i}"),
                input: format!("{{\"command\":\"cargo test --package core -- flaky_{i}\"}}"),
                ..Default::default()
            },
            3 => SessionEvent { id, kind: "tool_result".into(), tool_use_id: format!("tool-{}", i - 1), text: "running 12 tests\ntest result: ok. 12 passed; 0 failed".into(), ..Default::default() },
            _ => SessionEvent { id, kind: "tool_use".into(), tool: "Read".into(), tool_use_id: format!("read-{i}"), input: "{\"file_path\":\"/home/user/project/src/main.rs\"}".into(), ..Default::default() },
        };
        events.push(event);
    }
    events
}

fn rss_mb() -> Option<f64> {
    let status = std::fs::read_to_string("/proc/self/status").ok()?;
    let line = status.lines().find(|l| l.starts_with("VmRSS:"))?;
    let kb: f64 = line.split_whitespace().nth(1)?.parse().ok()?;
    Some(kb / 1024.)
}

fn main_thread_cpu_seconds() -> Option<f64> {
    cpu_from(&format!("/proc/self/task/{}/stat", std::process::id()))
}

fn cpu_seconds() -> Option<f64> {
    cpu_from("/proc/self/stat")
}

fn cpu_from(path: &str) -> Option<f64> {
    let stat = std::fs::read_to_string(path).ok()?;
    let rest = &stat[stat.rfind(')')? + 2..];
    let fields: Vec<&str> = rest.split_whitespace().collect();
    let utime: f64 = fields.get(11)?.parse().ok()?;
    let stime: f64 = fields.get(12)?.parse().ok()?;
    Some((utime + stime) / 100.)
}

struct Shared {
    frame_start: Option<Instant>,
    intervals: Vec<f64>,
    work: Vec<f64>,
    last: Option<Instant>,
}

struct BenchView {
    session: Entity<SessionView>,
    shared: Rc<RefCell<Shared>>,
}

impl Render for BenchView {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        self.shared.borrow_mut().frame_start = Some(Instant::now());
        div().size_full().font_family(crate::theme::UI_FONT).child(self.session.clone())
    }
}

fn percentile(sorted: &[f64], p: f64) -> f64 {
    if sorted.is_empty() {
        return 0.;
    }
    let index = ((sorted.len() as f64 - 1.) * p).round() as usize;
    sorted[index.min(sorted.len() - 1)]
}

pub fn run(args: BenchArgs, started: Instant, cx: &mut App) {
    cx.set_global(if args.dark { Theme::dark() } else { Theme::light() });
    let parse_start = Instant::now();
    let events = match &args.events {
        Some(path) => load_events(path, args.copies),
        None => synthetic(args.synthetic),
    };
    let event_count = events.len();
    let rss_before = rss_mb().unwrap_or_default();
    let bounds = Bounds::centered(None, size(px(1280.), px(900.)), cx);
    let shared = Rc::new(RefCell::new(Shared { frame_start: None, intervals: Vec::new(), work: Vec::new(), last: None }));
    let seconds = args.seconds;
    let speed = args.speed;
    cx.open_window(WindowOptions { window_bounds: Some(WindowBounds::Windowed(bounds)), ..Default::default() }, move |window, cx| {
        let session = cx.new(|cx| SessionView::from_events(events, cx));
        let ingest_ms = parse_start.elapsed().as_secs_f64() * 1000.;
        let items = session.read(cx).item_count();
        let view = cx.new(|_| BenchView { session: session.clone(), shared: shared.clone() });
        let first_frame_shared = shared.clone();
        window.on_next_frame(move |window, cx| {
            let first_frame = started.elapsed().as_secs_f64() * 1000.;
            let rss_loaded = rss_mb().unwrap_or_default();
            let cpu_start = cpu_seconds().unwrap_or_default();
            let main_start = main_thread_cpu_seconds().unwrap_or_default();
            let scroll_start = Instant::now();
            let direction = Rc::new(RefCell::new(-1.0f32));
            fn tick(
                window: &mut Window,
                cx: &mut App,
                session: Entity<SessionView>,
                shared: Rc<RefCell<Shared>>,
                direction: Rc<RefCell<f32>>,
                until: Instant,
                speed: f32,
                done: Rc<dyn Fn(&mut Window, &mut App)>,
            ) {
                let now = Instant::now();
                {
                    let mut s = shared.borrow_mut();
                    if let Some(last) = s.last {
                        s.intervals.push(now.duration_since(last).as_secs_f64() * 1000.);
                    }
                    if let Some(start) = s.frame_start.take() {
                        s.work.push(now.duration_since(start).as_secs_f64() * 1000.);
                    }
                    s.last = Some(now);
                }
                if now >= until {
                    done(window, cx);
                    return;
                }
                let list = session.read(cx).list_state().clone();
                let offset = list.logical_scroll_top();
                if offset.item_ix == 0 && offset.offset_in_item <= px(1.) && *direction.borrow() < 0. {
                    *direction.borrow_mut() = 1.;
                } else if list.is_following_tail() && *direction.borrow() > 0. {
                    *direction.borrow_mut() = -1.;
                }
                list.scroll_by(px(speed * *direction.borrow()));
                session.update(cx, |_, cx| cx.notify());
                window.on_next_frame(move |window, cx| tick(window, cx, session, shared, direction, until, speed, done));
            }
            let report_shared = first_frame_shared.clone();
            let done: Rc<dyn Fn(&mut Window, &mut App)> = Rc::new(move |_, cx| {
                let s = report_shared.borrow();
                let mut intervals = s.intervals.clone();
                let mut work = s.work.clone();
                intervals.sort_by(|a, b| a.partial_cmp(b).unwrap_or(std::cmp::Ordering::Equal));
                work.sort_by(|a, b| a.partial_cmp(b).unwrap_or(std::cmp::Ordering::Equal));
                let elapsed = scroll_start.elapsed().as_secs_f64();
                let frames = intervals.len();
                let cpu = cpu_seconds().unwrap_or_default() - cpu_start;
                let main_cpu = main_thread_cpu_seconds().unwrap_or_default() - main_start;
                let over = |limit: f64| intervals.iter().filter(|v| **v > limit).count();
                println!("events            {event_count}");
                println!("items             {items}");
                println!("ingest_ms         {ingest_ms:.1}");
                println!("first_frame_ms    {first_frame:.1}");
                println!("rss_mb_before     {rss_before:.1}");
                println!("rss_mb_loaded     {rss_loaded:.1}");
                println!("rss_mb_after      {:.1}", rss_mb().unwrap_or_default());
                println!("frames            {frames}");
                println!("fps               {:.1}", frames as f64 / elapsed);
                println!("interval_p50_ms   {:.2}", percentile(&intervals, 0.5));
                println!("interval_p95_ms   {:.2}", percentile(&intervals, 0.95));
                println!("interval_p99_ms   {:.2}", percentile(&intervals, 0.99));
                println!("interval_max_ms   {:.2}", intervals.last().copied().unwrap_or_default());
                println!("frames_over_8.3ms {}", over(8.34));
                println!("frames_over_16.7ms {}", over(16.7));
                println!("work_p50_ms       {:.2}", percentile(&work, 0.5));
                println!("work_p95_ms       {:.2}", percentile(&work, 0.95));
                println!("work_p99_ms       {:.2}", percentile(&work, 0.99));
                println!("cpu_ms_per_frame  {:.2}", if frames > 0 { cpu * 1000. / frames as f64 } else { 0. });
                println!("ui_thread_cpu_ms_per_frame {:.2}", if frames > 0 { main_cpu * 1000. / frames as f64 } else { 0. });
                cx.quit();
            });
            let until = Instant::now() + Duration::from_secs_f32(seconds);
            tick(window, cx, session.clone(), first_frame_shared, direction, until, speed, done);
        });
        view
    })
    .detach_and_log_err(cx);
    cx.activate(true);
}

