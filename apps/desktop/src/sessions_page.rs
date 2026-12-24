use std::collections::HashSet;
use std::time::Duration;

use gpui::{
    Animation, AnimationExt, AnyElement, Context, Entity, Focusable, FontWeight, SharedString, Transformation, Window, anchored,
    deferred, div, percentage, prelude::*, px,
};

use crate::api::Session;
use crate::inbox::{self, Key, Mark, State};
use crate::input::TextInput;
use crate::new_session::NewSession;
use crate::store::Store;
use crate::theme::{ActiveTheme, Theme};
use crate::ui::{self, Icon};
use crate::workspace::{Route, Workspace};

#[derive(Clone, Copy, PartialEq, Eq, Hash, Debug)]
pub enum Filter {
    All,
    Unread,
    Waiting,
    Working,
    Archived,
}

const FILTERS: [(Filter, &str); 5] = [
    (Filter::All, "All"),
    (Filter::Unread, "Unread"),
    (Filter::Waiting, "Needs input"),
    (Filter::Working, "Working"),
    (Filter::Archived, "Archived"),
];

fn empty_text(filter: Filter) -> &'static str {
    match filter {
        Filter::All => "No sessions yet.",
        Filter::Unread => "All caught up. Sessions with replies you have not read show up here.",
        Filter::Waiting => "Nothing needs you. Sessions where Claude asks a question or waits for permission show up here.",
        Filter::Working => "Claude is not working on anything right now.",
        Filter::Archived => "Nothing archived. Archiving a session stops its Claude and keeps it here.",
    }
}

const PINNED_UNREAD_ROWS: usize = 3;

pub struct SessionsPage {
    pub composer: Entity<NewSession>,
    pub search: Entity<TextInput>,
    pub filter: Filter,
    pub collapsed: HashSet<&'static str>,
    pub open_families: HashSet<Key>,
    pub sort_menu: bool,
}

pub fn first_session_commands(sandbox: Option<&str>) -> String {
    match sandbox {
        Some(name) => format!("ent claude {name}"),
        None => "ent new\nent claude".to_string(),
    }
}

impl SessionsPage {
    pub fn new(composer: Entity<NewSession>, search: Entity<TextInput>) -> Self {
        Self { composer, search, filter: Filter::All, collapsed: HashSet::new(), open_families: HashSet::new(), sort_menu: false }
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum Bucket {
    Today,
    Yesterday,
    Week,
    Older,
}

const BUCKETS: [(Bucket, &str, &str); 4] = [
    (Bucket::Today, "today", "Today"),
    (Bucket::Yesterday, "yesterday", "Yesterday"),
    (Bucket::Week, "week", "This week"),
    (Bucket::Older, "older", "Older"),
];

fn start_of_today() -> i64 {
    jiff::Zoned::now().start_of_day().map(|z| z.timestamp().as_second()).unwrap_or_else(|_| crate::time::now() - crate::time::now().rem_euclid(86400))
}

fn bucket(at: i64, today: i64) -> Bucket {
    let day = 86400;
    if at >= today {
        Bucket::Today
    } else if at >= today - day {
        Bucket::Yesterday
    } else if at >= today - 6 * day {
        Bucket::Week
    } else {
        Bucket::Older
    }
}

struct Group {
    key: &'static str,
    label: String,
    mark: Option<Mark>,
    rows: Vec<Key>,
}

fn matches(session: &Session, query: &str) -> bool {
    if query.is_empty() {
        return true;
    }
    let haystack = [inbox::title(session), session.sandbox_name.clone(), session.cwd.clone(), session.last_message.clone(), session.last_prompt.clone(), session.model.clone()].join(" ").to_lowercase();
    query.split_whitespace().all(|word| haystack.contains(word))
}

fn in_filter(store: &Store, session: &Session, filter: Filter) -> bool {
    if filter == Filter::Archived {
        return session.archived;
    }
    if session.archived {
        return false;
    }
    match filter {
        Filter::All => true,
        Filter::Unread => inbox::is_unread(store, session),
        Filter::Waiting => inbox::state(store, session) == State::Waiting,
        Filter::Working => inbox::state(store, session) == State::Working,
        Filter::Archived => false,
    }
}

pub fn spinner(id: impl Into<gpui::ElementId>, size: f32, color: gpui::Hsla) -> AnyElement {
    ui::icon(Icon::Spinner, size, color)
        .with_animation(id, Animation::new(Duration::from_millis(900)).repeat(), |svg, delta| svg.with_transformation(Transformation::rotate(percentage(delta))))
        .into_any_element()
}

pub fn mark_glyph(id: impl Into<gpui::ElementId>, mark: Mark, theme: &Theme) -> AnyElement {
    let slot = div().flex_none().size(px(16.)).flex().items_center().justify_center();
    match mark {
        Mark::Unread => slot.child(div().size(px(8.)).rounded_full().bg(theme.link)).into_any_element(),
        Mark::Working => slot.child(spinner(id, 15., theme.link)).into_any_element(),
        Mark::Waiting => slot.child(ui::icon(Icon::Help, 15., theme.warning)).into_any_element(),
        Mark::Idle => slot.child(ui::icon(Icon::Circle, 15., theme.faint)).into_any_element(),
    }
}

pub fn sidebar_mark(id: impl Into<gpui::ElementId>, mark: Mark, theme: &Theme) -> AnyElement {
    let slot = div().flex_none().size(px(14.)).flex().items_center().justify_center();
    match mark {
        Mark::Unread => slot.child(div().size(px(8.)).rounded_full().bg(theme.link)).into_any_element(),
        Mark::Working => slot.child(spinner(id, 13., theme.link)).into_any_element(),
        Mark::Waiting => slot.child(div().size(px(9.)).rounded_full().border_2().border_color(theme.warning).bg(theme.warning.opacity(0.35))).into_any_element(),
        Mark::Idle => slot.child(div().size(px(6.)).rounded_full().bg(theme.faint.opacity(0.6))).into_any_element(),
    }
}

fn row_time(store: &Store, session: &Session) -> String {
    if inbox::state(store, session) == State::Working {
        return "now".into();
    }
    match crate::time::ago(&session.updated_at).as_str() {
        "now" => "just now".into(),
        other => other.to_string(),
    }
}

fn chip(_theme: &Theme, which: Option<Icon>, label: impl Into<SharedString>, color: gpui::Hsla, bg: gpui::Hsla) -> gpui::Div {
    div()
        .flex_none()
        .h(px(20.))
        .px_1p5()
        .flex()
        .items_center()
        .gap_1()
        .rounded(px(5.))
        .bg(bg)
        .text_size(px(11.5))
        .text_color(color)
        .when_some(which, |d, which| d.child(ui::icon(which, 11., color)))
        .child(div().max_w(px(160.)).truncate().child(label.into()))
}

impl Workspace {
    pub fn focus_sessions_search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let handle = self.sessions_page.search.read(cx).focus_handle(cx);
        handle.focus(window, cx);
        cx.notify();
    }

    fn select_filter(&mut self, filter: Filter, cx: &mut Context<Self>) {
        self.sessions_page.filter = filter;
        cx.notify();
    }

    fn toggle_group(&mut self, key: &'static str, cx: &mut Context<Self>) {
        if !self.sessions_page.collapsed.remove(key) {
            self.sessions_page.collapsed.insert(key);
        }
        cx.notify();
    }

    fn toggle_page_family(&mut self, key: Key, cx: &mut Context<Self>) {
        if !self.sessions_page.open_families.remove(&key) {
            self.sessions_page.open_families.insert(key);
        }
        cx.notify();
    }

    pub fn confirm_delete_session(&mut self, sandbox_id: String, session_id: String, window: &mut Window, cx: &mut Context<Self>) {
        let title = self.store.read(cx).session(&sandbox_id, &session_id).map(inbox::title).unwrap_or_default();
        let body = format!("“{title}” and its transcript are removed from the sandbox for good. This can’t be undone.");
        self.pending_confirm = Some(Box::new(move |this: &mut Workspace, window: &mut Window, cx: &mut Context<Workspace>| {
            if this.route == Route::Session(sandbox_id.clone(), session_id.clone()) {
                this.navigate_home(window, cx);
            }
            this.store.update(cx, |store, cx| store.delete_session(sandbox_id, session_id, cx));
        }));
        let dialog = cx.new(|cx| crate::dialogs::Dialog::confirm_action("Delete this session?".into(), body, "Delete session".into(), true, window, cx));
        self.open_dialog(dialog, window, cx);
    }

    fn session_action(&mut self, session: &Session, action: &'static str, window: &mut Window, cx: &mut Context<Self>) {
        let (sandbox_id, session_id) = (session.sandbox_id.clone(), session.id.clone());
        match action {
            "stop" => self.store.update(cx, |store, cx| store.interrupt_session(sandbox_id, session_id, cx)),
            "archive" => self.run(crate::palette::Command::ArchiveSession(sandbox_id, session_id), window, cx),
            "restore" => self.store.update(cx, |store, cx| store.archive_session(sandbox_id, session_id, false, cx)),
            "delete" => self.confirm_delete_session(sandbox_id, session_id, window, cx),
            _ => {}
        }
    }

    pub fn session_list_row(&self, session: &Session, members: &[Session], show_sandbox: bool, prefix: &str, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let state = inbox::state(store, session);
        let key = inbox::key(session);
        let id_base = format!("{prefix}-{}-{}", session.sandbox_id, session.id);
        let unread = session.unread && state != State::Working;
        let mark = if session.unread && state == State::Ready {
            Mark::Unread
        } else {
            match state {
                State::Working => Mark::Working,
                State::Waiting => Mark::Waiting,
                State::Ready => Mark::Idle,
            }
        };
        let preview = inbox::preview(store, session);
        let model = inbox::model_version(&session.model);
        let family_open = self.sessions_page.open_families.contains(&key);
        let family_mark = inbox::most_urgent(members.iter().map(|m| inbox::family_mark(store, m)));
        let actions: Vec<(&'static str, Icon, &'static str)> = if session.archived {
            vec![("restore", Icon::ArchiveRestore, "Restore"), ("delete", Icon::Trash, "Delete")]
        } else if matches!(state, State::Working | State::Waiting) {
            vec![("stop", Icon::Stop, "Stop Claude")]
        } else {
            vec![("archive", Icon::Archive, "Archive")]
        };
        let time = row_time(store, session);
        let origin = session.origin.clone();
        let group: SharedString = format!("row-{id_base}").into();
        let route = Route::Session(session.sandbox_id.clone(), session.id.clone());
        let tone = match family_mark {
            Mark::Waiting => theme.warning,
            Mark::Working | Mark::Unread => theme.link,
            Mark::Idle => theme.muted,
        };
        let family_key = key.clone();
        let mut row = div()
            .id(SharedString::from(format!("{id_base}-row")))
            .group(group.clone())
            .relative()
            .w_full()
            .min_h(px(54.))
            .px_2()
            .py_2()
            .flex()
            .items_center()
            .gap_3()
            .rounded(px(8.))
            .cursor_pointer()
            .hover(|s| s.bg(theme.hover))
            .on_click(cx.listener(move |this, _, window, cx| this.navigate(route.clone(), window, cx)))
            .child(mark_glyph(SharedString::from(format!("{id_base}-glyph")), mark, &theme))
            .child(
                div()
                    .flex_1()
                    .min_w(px(160.))
                    .flex()
                    .flex_col()
                    .gap_0p5()
                    .child(
                        div()
                            .truncate()
                            .text_size(px(13.5))
                            .text_color(if session.archived { theme.muted } else { theme.text })
                            .when(unread, |d| d.font_weight(FontWeight::SEMIBOLD))
                            .child(inbox::title(session)),
                    )
                    .when(!preview.is_empty(), |d| d.child(div().truncate().text_size(px(12.5)).text_color(if unread { theme.muted } else { theme.faint }).child(preview))),
            )
            .child(
                div()
                    .flex_shrink(1.)
                    .min_w_0()
                    .max_w(px(420.))
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .overflow_hidden()
                    .when(show_sandbox, |d| d.child(chip(&theme, Some(Icon::Sandbox), session.sandbox_name.clone(), theme.muted, theme.field)))
                    .when(!members.is_empty(), |d| {
                        d.child(
                            div()
                                .id(SharedString::from(format!("{id_base}-family")))
                                .child(chip(&theme, None, if family_open { "Hide".to_string() } else { format!("+{}", members.len()) }, tone, theme.field))
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    cx.stop_propagation();
                                    this.toggle_page_family(family_key.clone(), cx);
                                })),
                        )
                    })
                    .when(!session.cwd.is_empty(), |d| d.child(chip(&theme, Some(Icon::Folder), ui::short_path(&session.cwd), theme.muted, theme.field)))
                    .when(!model.is_empty(), |d| d.child(div().flex_none().text_size(px(12.)).text_color(theme.muted).child(model)))
                    .when_some(origin.filter(|o| o.kind == "routine"), |d, _| d.child(chip(&theme, Some(Icon::Repeat), "routine", theme.link, theme.link.opacity(0.1))))
                    .when_some(session.origin.clone().filter(|o| o.kind == "slack"), |d, o| d.child(chip(&theme, None, if o.name.is_empty() { "Slack".to_string() } else { o.name.clone() }, theme.link, theme.link.opacity(0.1)))),
            )
            .child(div().flex_none().w(px(52.)).text_right().text_size(px(12.)).text_color(if time == "now" { theme.link } else { theme.faint }).group_hover(group.clone(), |s| s.invisible()).child(time));
        let mut buttons = div()
            .absolute()
            .right(px(6.))
            .top_0()
            .bottom_0()
            .flex()
            .items_center()
            .gap_1()
            .invisible()
            .group_hover(group, |s| s.visible());
        for (action, which, label) in actions {
            let target = session.clone();
            buttons = buttons.child(
                div()
                    .id(SharedString::from(format!("{id_base}-{action}")))
                    .size(px(28.))
                    .rounded(px(6.))
                    .flex()
                    .items_center()
                    .justify_center()
                    .bg(theme.elevated)
                    .border_1()
                    .border_color(theme.border)
                    .cursor_pointer()
                    .hover(|s| s.bg(theme.hover))
                    .tooltip(move |_, cx| cx.new(|_| crate::workspace::Tip(label)).into())
                    .child(ui::icon(which, 14., if action == "delete" { theme.danger } else { theme.muted }))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        cx.stop_propagation();
                        this.session_action(&target, action, window, cx);
                    })),
            );
        }
        row = row.child(buttons);
        if members.is_empty() || !family_open {
            return row.into_any_element();
        }
        let mut column = div().flex().flex_col().child(row);
        let mut children = div().pl_6().flex().flex_col();
        for member in members {
            children = children.child(self.session_list_row(member, &[], show_sandbox, &format!("{prefix}-m"), cx));
        }
        column = column.child(children);
        column.into_any_element()
    }

    fn render_group(&self, group: &Group, rows: &[Key], members_of: &dyn Fn(&Key) -> Vec<Session>, searching: bool, cx: &mut Context<Self>) -> AnyElement {
        let theme = *cx.theme();
        let open = searching || !self.sessions_page.collapsed.contains(group.key);
        let key = group.key;
        let mut section = div().flex().flex_col().gap_0p5().child(
            div()
                .id(SharedString::from(format!("group-{key}")))
                .h(px(30.))
                .px_1()
                .flex()
                .items_center()
                .gap_2()
                .cursor_pointer()
                .rounded(px(6.))
                .hover(|s| s.bg(theme.hover))
                .on_click(cx.listener(move |this, _, _, cx| this.toggle_group(key, cx)))
                .child(ui::icon(if open { Icon::ChevronDown } else { Icon::ChevronRight }, 13., theme.faint))
                .when_some(group.mark, |d, mark| d.child(mark_glyph(SharedString::from(format!("group-glyph-{key}")), mark, &theme)))
                .child(div().text_size(px(13.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child(group.label.clone()))
                .child(div().text_size(px(12.5)).text_color(theme.faint).child(group.rows.len().to_string())),
        );
        if open {
            let store = self.store.read(cx);
            let sessions: Vec<Session> = rows.iter().filter_map(|(a, b)| store.session(a, b).cloned()).collect();
            let mut list = div().flex().flex_col();
            for session in &sessions {
                let members = members_of(&inbox::key(session));
                list = list.child(self.session_list_row(session, &members, true, key, cx));
            }
            section = section.child(list);
        }
        section.into_any_element()
    }

    pub fn render_sessions(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let theme = *cx.theme();
        let store = self.store.read(cx);
        let loaded = store.loaded || !store.sessions.is_empty();
        let load_failed = !loaded && store.load_error.is_some();
        let all: Vec<&Session> = store.sessions.iter().collect();
        let filter = self.sessions_page.filter;
        let query = self.sessions_page.search.read(cx).text().trim().to_lowercase();
        let live: Vec<&Session> = all.iter().copied().filter(|s| !s.archived).collect();
        let unread_families: Vec<inbox::Family> = inbox::families(&live).into_iter().filter(|f| inbox::family_is_unread(store, f)).collect();
        let counts: Vec<usize> = FILTERS
            .iter()
            .map(|(f, _)| if *f == Filter::Unread { unread_families.len() } else { all.iter().filter(|s| in_filter(store, s, *f)).count() })
            .collect();
        let any_unread = all.iter().any(|s| inbox::is_unread(store, s));
        let visible: Vec<&Session> = all.iter().copied().filter(|s| matches(s, &query) && in_filter(store, s, filter)).collect();
        let families: Vec<(Key, Vec<Session>)> = if query.is_empty() && filter == Filter::All {
            inbox::families(&visible).into_iter().map(|f| (inbox::key(f.root), f.members.into_iter().cloned().collect())).collect()
        } else if query.is_empty() && filter == Filter::Unread {
            unread_families.iter().map(|f| (inbox::key(f.root), f.members.iter().map(|m| (*m).clone()).collect())).collect()
        } else {
            visible.iter().map(|s| (inbox::key(s), Vec::new())).collect()
        };
        let members_by_root: std::collections::HashMap<Key, Vec<Session>> = families.iter().cloned().collect();
        let members_of = move |key: &Key| members_by_root.get(key).cloned().unwrap_or_default();
        let mut roots: Vec<&Session> = families.iter().filter_map(|(k, _)| store.session(&k.0, &k.1)).collect();
        if filter == Filter::Working {
            roots.sort_by_key(|s| std::cmp::Reverse(inbox::started(s)));
        }
        let today = start_of_today();
        let latest = |s: &Session| std::iter::once(inbox::updated(s)).chain(members_of(&inbox::key(s)).iter().map(inbox::updated)).max().unwrap_or_default();
        let mut groups: Vec<Group> = Vec::new();
        if self.settings_sort_by_opened() {
            let opened = |s: &Session| std::iter::once(store.opened_at(s)).chain(members_of(&inbox::key(s)).iter().map(|m| store.opened_at(m))).max().unwrap_or(0);
            let mut ordered: Vec<&Session> = roots.clone();
            ordered.sort_by_key(|s| std::cmp::Reverse((opened(s), inbox::updated(s))));
            for (b, key, label) in BUCKETS {
                let rows: Vec<Key> = ordered.iter().filter(|s| opened(s) > 0 && bucket(opened(s) / 1000, today) == b).map(|s| inbox::key(s)).collect();
                if !rows.is_empty() {
                    groups.push(Group { key, label: format!("Opened {}", label.to_lowercase()), mark: None, rows });
                }
            }
            let never: Vec<Key> = ordered.iter().filter(|s| opened(s) == 0).map(|s| inbox::key(s)).collect();
            if !never.is_empty() {
                groups.push(Group { key: "never", label: "Not opened yet".into(), mark: None, rows: never });
            }
        } else {
            let mut rest: Vec<&Session> = roots.clone();
            if filter == Filter::All {
                let needs = |s: &Session| {
                    let members = members_of(&inbox::key(s));
                    inbox::family_needs_input(store, &inbox::Family { root: s, members: members.iter().collect() })
                };
                let unread = |s: &Session| {
                    let members = members_of(&inbox::key(s));
                    inbox::family_is_unread(store, &inbox::Family { root: s, members: members.iter().collect() })
                };
                let waiting: Vec<Key> = roots.iter().filter(|s| needs(s)).map(|s| inbox::key(s)).collect();
                let unread_rows: Vec<Key> = roots.iter().filter(|s| unread(s)).map(|s| inbox::key(s)).collect();
                let mut working_roots: Vec<&Session> = roots
                    .iter()
                    .filter(|s| !waiting.contains(&inbox::key(s)) && !unread_rows.contains(&inbox::key(s)) && inbox::state(store, s) == State::Working)
                    .copied()
                    .collect();
                working_roots.sort_by_key(|s| std::cmp::Reverse(inbox::started(s)));
                let working: Vec<Key> = working_roots.iter().map(|s| inbox::key(s)).collect();
                rest.retain(|s| {
                    let k = inbox::key(s);
                    !waiting.contains(&k) && !unread_rows.contains(&k) && !working.contains(&k)
                });
                if !waiting.is_empty() {
                    groups.push(Group { key: "waiting", label: "Needs input".into(), mark: Some(Mark::Waiting), rows: waiting });
                }
                if !unread_rows.is_empty() {
                    groups.push(Group { key: "unread", label: "Unread".into(), mark: Some(Mark::Unread), rows: unread_rows });
                }
                if !working.is_empty() {
                    groups.push(Group { key: "working", label: "Working".into(), mark: Some(Mark::Working), rows: working });
                }
            }
            for (b, key, label) in BUCKETS {
                let rows: Vec<Key> = rest.iter().filter(|s| bucket(latest(s), today) == b).map(|s| inbox::key(s)).collect();
                if !rows.is_empty() {
                    groups.push(Group { key, label: label.into(), mark: None, rows });
                }
            }
        }
        let pin = filter == Filter::All && query.is_empty();
        let total = all.len();
        let families_empty = families.is_empty();
        let searching = !query.is_empty();
        let filtered = searching || !matches!(filter, Filter::All | Filter::Archived);
        let sort_label = if self.settings_sort_by_opened() { "Recently opened" } else { "Last updated" };
        let search_focused = self.sessions_page.search.read(cx).focus_handle(cx).is_focused(_window);
        let slash_jumps_to_search = !search_focused && !self.sessions_page.composer.read(cx).holds_focus(_window, cx);

        let mut body = div()
            .w_full()
            .max_w(px(1100.))
            .mx_auto()
            .px_10()
            .pt(px(36.))
            .pb_12()
            .flex()
            .flex_col()
            .gap_5()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(div().text_size(px(26.)).line_height(px(32.)).font_weight(FontWeight::BOLD).text_color(theme.text).child("Sessions"))
                    .child(div().text_size(px(13.5)).text_color(theme.muted).child("Claude Code across your sandboxes.")),
            )
            .child(self.sessions_page.composer.clone());

        if pin {
            let mut pinned = div().flex().flex_col().gap_2();
            let mut any = false;
            for group in groups.iter().filter(|g| g.key == "waiting" || g.key == "unread") {
                any = true;
                let capped = group.key == "unread" && group.rows.len() > PINNED_UNREAD_ROWS;
                let rows: Vec<Key> = if capped { group.rows[..PINNED_UNREAD_ROWS].to_vec() } else { group.rows.clone() };
                pinned = pinned.child(self.render_group(group, &rows, &members_of, false, cx));
                if capped && !self.sessions_page.collapsed.contains("unread") {
                    let count = group.rows.len();
                    pinned = pinned.child(div().pl_6().child(ui::button("all-unread", format!("All {count} unread")).small().ghost().on_click(cx.listener(|this, _, _, cx| this.select_filter(Filter::Unread, cx)))));
                }
            }
            if any {
                body = body.child(pinned);
            }
        }

        if load_failed {
            body = body.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .text_size(px(13.))
                    .text_color(theme.faint)
                    .child(ui::icon(Icon::Alert, 14., theme.faint))
                    .child("Could not load your sessions.")
                    .child(ui::button("sessions-retry", "Try again").small().ghost().on_click(cx.listener(|this, _, _, cx| this.store.update(cx, |store, cx| store.reload(cx))))),
            );
            return div().id("sessions-page").size_full().overflow_y_scroll().bg(theme.page).child(body).into_any_element();
        }
        if !loaded {
            body = body.child(div().flex().items_center().gap_2().text_size(px(13.)).text_color(theme.faint).child(spinner("sessions-loading", 13., theme.faint)).child("Loading sessions…"));
            return div().id("sessions-page").size_full().overflow_y_scroll().bg(theme.page).child(body).into_any_element();
        }
        if total == 0 {
            let first_sandbox = self.store.read(cx).sandboxes.first().map(|sandbox| sandbox.name.clone());
            body = body.child(
                ui::grouped(&theme)
                    .p_8()
                    .items_center()
                    .gap_2()
                    .child(ui::icon(Icon::Message, 24., theme.muted))
                    .child(div().text_size(px(16.)).font_weight(FontWeight::SEMIBOLD).text_color(theme.text).child("No Claude sessions yet"))
                    .child(div().text_size(px(13.)).text_color(theme.muted).child("Sessions you start here or from a terminal show up as soon as Claude Code runs in a sandbox."))
                    .child(div().mt_2().px_3().py_2().rounded(px(8.)).bg(theme.code_bg).child(ui::mono(first_session_commands(first_sandbox.as_deref())).text_color(theme.text))),
            );
            return div().id("sessions-page").size_full().overflow_y_scroll().bg(theme.page).child(body).into_any_element();
        }

        let mut tabs = div().flex().items_center().gap_1();
        for (i, (f, label)) in FILTERS.iter().enumerate() {
            let selected = *f == filter;
            let f = *f;
            tabs = tabs.child(
                div()
                    .id(("session-filter", i))
                    .h(px(32.))
                    .px_2p5()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .cursor_pointer()
                    .border_b_2()
                    .border_color(if selected { theme.text } else { gpui::transparent_black() })
                    .text_size(px(13.))
                    .text_color(if selected { theme.text } else { theme.muted })
                    .when(selected, |d| d.font_weight(FontWeight::MEDIUM))
                    .hover(|s| s.text_color(theme.text))
                    .on_click(cx.listener(move |this, _, _, cx| this.select_filter(f, cx)))
                    .child(*label)
                    .child(div().px_1().rounded(px(4.)).bg(theme.field).text_size(px(11.)).text_color(theme.muted).child(counts[i].to_string())),
            );
        }
        let sort_open = self.sessions_page.sort_menu;
        let sort = div()
            .flex()
            .flex_col()
            .child(
                div()
                    .id("session-sort")
                    .h(px(30.))
                    .px_2p5()
                    .flex()
                    .items_center()
                    .gap_1p5()
                    .rounded(px(7.))
                    .border_1()
                    .border_color(theme.border)
                    .cursor_pointer()
                    .hover(|s| s.bg(theme.hover))
                    .text_size(px(12.5))
                    .text_color(theme.text)
                    .tooltip(|_, cx| cx.new(|_| crate::workspace::Tip("Sort sessions")).into())
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.sessions_page.sort_menu = !this.sessions_page.sort_menu;
                        cx.notify();
                    }))
                    .child(ui::icon(Icon::Sort, 13., theme.muted))
                    .child(sort_label)
                    .child(ui::icon(Icon::ChevronDown, 12., theme.faint)),
            )
            .when(sort_open, |d| {
                let by_opened = self.settings_sort_by_opened();
                d.child(deferred(
                    anchored().child(
                        div()
                            .id("sort-menu")
                            .mt_1()
                            .p_1()
                            .w(px(180.))
                            .rounded(px(10.))
                            .border_1()
                            .border_color(theme.border_strong)
                            .bg(theme.elevated)
                            .shadow_lg()
                            .on_mouse_down_out(cx.listener(|this, _, _, cx| {
                                this.sessions_page.sort_menu = false;
                                cx.notify();
                            }))
                            .children([(false, "Last updated"), (true, "Recently opened")].into_iter().map(|(opened, label)| {
                                div()
                                    .id(SharedString::from(format!("sort-{label}")))
                                    .h(px(30.))
                                    .px_2p5()
                                    .flex()
                                    .items_center()
                                    .rounded(px(6.))
                                    .cursor_pointer()
                                    .text_size(px(13.))
                                    .text_color(theme.text)
                                    .hover(|s| s.bg(theme.hover))
                                    .on_click(cx.listener(move |this, _, _, cx| {
                                        this.sessions_page.sort_menu = false;
                                        this.set_sort_by_opened(opened, cx);
                                    }))
                                    .child(div().flex_1().child(label))
                                    .when(opened == by_opened, |d| d.child(ui::icon(Icon::Check, 13., theme.muted)))
                            })),
                    ),
                ))
            });
        let search = div()
            .id("session-search")
            .flex_1()
            .min_w(px(180.))
            .max_w(px(240.))
            .h(px(30.))
            .px_2p5()
            .flex()
            .items_center()
            .gap_2()
            .rounded(px(7.))
            .border_1()
            .border_color(if search_focused { theme.focus_ring } else { theme.border })
            .cursor_text()
            .on_click(cx.listener(|this, _, window, cx| this.focus_sessions_search(window, cx)))
            .child(ui::icon(Icon::Search, 14., theme.faint))
            .child(div().flex_1().min_w_0().overflow_hidden().text_size(px(13.)).text_color(theme.text).child(self.sessions_page.search.clone()))
            .when(slash_jumps_to_search, |d| d.child(ui::kbd("/", cx)));
        body = body.child(
            div()
                .flex()
                .flex_wrap()
                .items_center()
                .gap_3()
                .border_b_1()
                .border_color(theme.border)
                .child(div().flex_none().child(tabs))
                .child(div().flex_1().min_w(px(0.)))
                .when(any_unread, |d| d.child(ui::button("mark-all-read", "Mark all read").icon(Icon::Check).small().ghost().on_click(cx.listener(|this, _, _, cx| this.store.update(cx, |store, cx| store.mark_all_read(cx))))))
                .child(sort)
                .child(search)
                .pb_1(),
        );

        if families_empty {
            let text = if searching { "No sessions match." } else { empty_text(filter) };
            body = body.child(
                div()
                    .py_10()
                    .flex()
                    .flex_col()
                    .items_center()
                    .gap_3()
                    .child(ui::icon(Icon::Search, 18., theme.faint))
                    .child(div().max_w(px(420.)).text_center().text_size(px(13.)).text_color(theme.muted).child(text))
                    .when(filtered, |d| {
                        d.child(ui::button("clear-filters", if !searching { "Show all sessions" } else if matches!(filter, Filter::All) { "Clear search" } else { "Clear search and filter" }).small().on_click(cx.listener(|this, _, _, cx| {
                            this.sessions_page.filter = Filter::All;
                            this.sessions_page.search.update(cx, |s, cx| s.set_text("", cx));
                            cx.notify();
                        })))
                    }),
            );
        } else {
            let mut list = div().flex().flex_col().gap_3();
            for group in groups.iter().filter(|g| !(pin && (g.key == "waiting" || g.key == "unread"))) {
                list = list.child(self.render_group(group, &group.rows, &members_of, searching, cx));
            }
            body = body.child(list);
        }
        div().id("sessions-page").size_full().overflow_y_scroll().bg(theme.page).child(body).into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_empty_page_names_a_sandbox_you_have() {
        assert_eq!(first_session_commands(Some("mossy-oak")), "ent claude mossy-oak");
        assert_eq!(first_session_commands(None), "ent new\nent claude");
    }
}
