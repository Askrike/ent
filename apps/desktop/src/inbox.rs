use std::collections::HashMap;

use crate::api::Session;
use crate::store::Store;
use crate::time::parse_rfc3339;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum State {
    Ready,
    Working,
    Waiting,
}

#[derive(Clone, Copy, PartialEq, Eq, Debug, PartialOrd, Ord)]
pub enum Mark {
    Waiting,
    Unread,
    Working,
    Idle,
}

pub type Key = (String, String);

pub fn key(session: &Session) -> Key {
    (session.sandbox_id.clone(), session.id.clone())
}

pub fn parent_key(session: &Session) -> Option<Key> {
    if session.parent_id.is_empty() {
        return None;
    }
    let sandbox = if session.parent_sandbox_id.is_empty() { &session.sandbox_id } else { &session.parent_sandbox_id };
    Some((sandbox.clone(), session.parent_id.clone()))
}

pub fn working_through_queue(session: &Session) -> bool {
    session.running && (session.working || (!session.waiting && session.pending > 0))
}

fn asks(store: &Store, session: &Session) -> bool {
    let matches = |sandbox_id: &str, claude_id: &str| sandbox_id == session.sandbox_id && claude_id == session.id;
    !session.sign_in.is_empty()
        || !session.secret.is_empty()
        || store.app_requests.iter().any(|r| matches(&r.sandbox_id, &r.claude_id))
        || store.secret_requests.iter().any(|r| matches(&r.sandbox_id, &r.claude_id))
}

pub fn state(store: &Store, session: &Session) -> State {
    if !session.running {
        return State::Ready;
    }
    if asks(store, session) {
        return State::Waiting;
    }
    if session.working {
        return State::Working;
    }
    if session.waiting {
        return State::Waiting;
    }
    if working_through_queue(session) { State::Working } else { State::Ready }
}

pub fn is_unread(store: &Store, session: &Session) -> bool {
    session.unread && state(store, session) == State::Ready
}

pub fn mark(store: &Store, session: &Session) -> Mark {
    if session.archived {
        return Mark::Idle;
    }
    if session.running && asks(store, session) {
        return Mark::Waiting;
    }
    if session.running && session.waiting && !session.working {
        return Mark::Waiting;
    }
    if working_through_queue(session) {
        return Mark::Working;
    }
    if session.unread { Mark::Unread } else { Mark::Idle }
}

pub fn family_mark(store: &Store, session: &Session) -> Mark {
    if session.archived {
        return Mark::Idle;
    }
    match state(store, session) {
        State::Waiting => Mark::Waiting,
        State::Working => Mark::Working,
        State::Ready if session.unread => Mark::Unread,
        State::Ready => Mark::Idle,
    }
}

pub fn most_urgent(marks: impl IntoIterator<Item = Mark>) -> Mark {
    marks.into_iter().min().unwrap_or(Mark::Idle)
}

pub fn updated(session: &Session) -> i64 {
    parse_rfc3339(&session.updated_at).unwrap_or_default()
}

pub fn started(session: &Session) -> i64 {
    parse_rfc3339(if session.started_at.is_empty() { &session.updated_at } else { &session.started_at }).unwrap_or_default()
}

pub struct Family<'a> {
    pub root: &'a Session,
    pub members: Vec<&'a Session>,
}

pub fn families<'a>(sessions: &[&'a Session]) -> Vec<Family<'a>> {
    let by_key: HashMap<Key, &'a Session> = sessions.iter().map(|s| (key(s), *s)).collect();
    let root_of = |session: &'a Session| -> &'a Session {
        let mut root = session;
        let mut seen = vec![key(session)];
        while let Some(parent) = parent_key(root).filter(|k| by_key.contains_key(k)) {
            if seen.contains(&parent) {
                return session;
            }
            seen.push(parent.clone());
            root = by_key[&parent];
        }
        root
    };
    let mut order: Vec<Key> = Vec::new();
    let mut grouped: HashMap<Key, Family<'a>> = HashMap::new();
    for session in sessions {
        let root = root_of(session);
        let root_key = key(root);
        let family = grouped.entry(root_key.clone()).or_insert_with(|| {
            order.push(root_key.clone());
            Family { root, members: Vec::new() }
        });
        if !std::ptr::eq(root, *session) {
            family.members.push(session);
        }
    }
    order.into_iter().filter_map(|k| grouped.remove(&k)).collect()
}

pub fn family_needs_input(store: &Store, family: &Family) -> bool {
    std::iter::once(family.root).chain(family.members.iter().copied()).any(|s| state(store, s) == State::Waiting)
}

pub fn family_is_unread(store: &Store, family: &Family) -> bool {
    !family_needs_input(store, family) && std::iter::once(family.root).chain(family.members.iter().copied()).any(|s| is_unread(store, s))
}

fn needs_attention(store: &Store, session: &Session) -> bool {
    !session.archived && (working_through_queue(session) || (session.running && (session.waiting || asks(store, session))) || session.unread)
}

pub struct Entry {
    pub root: Key,
    pub root_shown: bool,
    pub children: Vec<Key>,
}

pub struct Inbox {
    pub entries: Vec<Entry>,
    pub attention: usize,
}

pub fn inbox(store: &Store, current: Option<&Key>) -> Inbox {
    let everything: Vec<Session> = store
        .sessions
        .iter()
        .filter(|s| !s.archived)
        .map(|s| {
            let mut s = s.clone();
            if current == Some(&key(&s)) {
                s.unread = false;
            }
            s
        })
        .collect();
    let refs: Vec<&Session> = everything.iter().collect();
    let order = |s: &Session| if mark(store, s) == Mark::Working { parse_rfc3339(&s.started_at).unwrap_or_default() } else { updated(s) };
    let mut ranked: Vec<(Mark, i64, Entry, usize)> = Vec::new();
    for family in families(&refs) {
        let root_shown = needs_attention(store, family.root);
        let mut children: Vec<&Session> = family.members.iter().copied().filter(|s| needs_attention(store, s)).collect();
        children.sort_by(|a, b| mark(store, a).cmp(&mark(store, b)).then(order(b).cmp(&order(a))));
        let shown: Vec<&Session> = if root_shown { std::iter::once(family.root).chain(children.iter().copied()).collect() } else { children.clone() };
        if shown.is_empty() {
            continue;
        }
        let urgency = most_urgent(shown.iter().map(|s| mark(store, s)));
        let latest = shown.iter().map(|s| order(s)).max().unwrap_or_default();
        let asking = usize::from(root_shown && matches!(mark(store, family.root), Mark::Waiting | Mark::Unread)) + children.iter().filter(|c| mark(store, c) == Mark::Waiting).count();
        ranked.push((urgency, latest, Entry { root: key(family.root), root_shown, children: children.iter().map(|s| key(s)).collect() }, asking));
    }
    ranked.sort_by(|a, b| a.0.cmp(&b.0).then(b.1.cmp(&a.1)));
    let attention = ranked.iter().map(|r| r.3).sum();
    Inbox { entries: ranked.into_iter().map(|r| r.2).collect(), attention }
}

pub const SIDEBAR_INBOX_SHOWN: usize = 5;

pub fn cap_sidebar_inbox<T>(entries: Vec<T>, keep: impl Fn(&T) -> bool) -> (Vec<T>, usize) {
    let total = entries.len();
    let shown: Vec<T> = entries.into_iter().enumerate().filter(|(index, entry)| *index < SIDEBAR_INBOX_SHOWN || keep(entry)).map(|(_, entry)| entry).collect();
    let hidden = total - shown.len();
    (shown, hidden)
}

pub fn entry_asks(store: &Store, entry: &Entry) -> bool {
    let root = entry.root_shown.then_some(&entry.root);
    root.into_iter().chain(entry.children.iter()).filter_map(|(a, b)| store.session(a, b)).any(|s| mark(store, s) == Mark::Waiting)
}

pub fn orphan_logins(store: &Store) -> Vec<&crate::api::LoginRequest> {
    store
        .logins
        .iter()
        .filter(|l| !store.sessions.iter().any(|s| !s.archived && s.sandbox_id == l.sandbox_id && s.id == l.claude_id))
        .collect()
}

pub fn recent<'a>(store: &'a Store, current: Option<&Key>, limit: usize) -> Vec<&'a Session> {
    let mut list = store.recent_sessions();
    if let Some(at) = current.and_then(|c| list.iter().position(|s| &key(s) == c)) {
        let session = list.remove(at);
        list.insert(0, session);
    }
    list.truncate(limit);
    list
}

pub fn preview(store: &Store, session: &Session) -> String {
    if !session.sign_in.is_empty() {
        return format!("Sign in to {}", session.sign_in);
    }
    if !session.secret.is_empty() {
        return format!("Paste {}", session.secret);
    }
    if state(store, session) == State::Waiting && !session.waiting_for.trim().is_empty() {
        return session.waiting_for.trim().to_string();
    }
    let message = crate::plain::preview_line(&session.last_message, 300);
    if !message.is_empty() {
        return message;
    }
    prompt_summary(&session.last_prompt)
}

pub fn prompt_summary(text: &str) -> String {
    let text = text.trim();
    let mut lines: Vec<&str> = text.lines().collect();
    let mut files = Vec::new();
    while let Some(last) = lines.last() {
        match last.trim().strip_prefix("/home/user/.ent/uploads/").and_then(|rest| rest.split_once('/')) {
            Some((_, name)) if !name.contains('/') && !name.is_empty() => {
                files.insert(0, name.to_string());
                lines.pop();
            }
            _ => break,
        }
    }
    let typed = if files.is_empty() { text.to_string() } else { lines.join("\n").trim_end().to_string() };
    if !typed.trim().is_empty() || files.is_empty() {
        return typed;
    }
    format!("📎 {}", files.join(", "))
}

fn title_prompt(text: &str) -> String {
    let summary = prompt_summary(text).trim().to_string();
    if summary == "/clear" { String::new() } else { summary }
}

pub fn title(session: &Session) -> String {
    let title = session.title.trim();
    let title = if title.is_empty() { title_prompt(&session.first_prompt) } else { title.to_string() };
    let title = if title.is_empty() { title_prompt(&session.last_prompt) } else { title };
    let title = title.trim();
    if title.is_empty() {
        return format!("Session {}", session.id.chars().take(8).collect::<String>());
    }
    title.lines().next().unwrap_or_default().to_string()
}

pub fn model_version(model: &str) -> String {
    if model.is_empty() {
        return String::new();
    }
    let lower = model.to_ascii_lowercase();
    for family in ["opus", "sonnet", "haiku", "fable"] {
        let Some(at) = lower.find(&format!("{family}-")) else { continue };
        let rest = &lower[at + family.len() + 1..];
        let numbers: Vec<&str> = rest.split('-').take(2).collect();
        let major = numbers.first().filter(|n| (1..=2).contains(&n.len()) && n.chars().all(|c| c.is_ascii_digit()));
        let Some(major) = major else { continue };
        let minor = numbers.get(1).filter(|n| (1..=2).contains(&n.len()) && n.chars().all(|c| c.is_ascii_digit()));
        let name = format!("{}{}", family[..1].to_uppercase(), &family[1..]);
        return match minor {
            Some(minor) => format!("{name} {major}.{minor}"),
            None => format!("{name} {major}"),
        };
    }
    model.to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_sidebar_shows_five_entries_and_counts_the_rest_keeping_any_that_must_stay_in_view() {
        let entries = vec!["a", "b", "c", "d", "e", "f", "waiting", "h", "open"];
        let (shown, hidden) = cap_sidebar_inbox(entries, |entry| *entry == "waiting" || *entry == "open");
        assert_eq!(shown, vec!["a", "b", "c", "d", "e", "waiting", "open"]);
        assert_eq!(hidden, 2);
        assert_eq!(cap_sidebar_inbox(vec!["a", "b"], |_| false), (vec!["a", "b"], 0));
    }

    #[test]
    fn a_session_that_starts_with_clear_is_not_titled_clear() {
        let session = |first: &str, last: &str| Session { id: "abcdef123456".into(), first_prompt: first.into(), last_prompt: last.into(), ..Default::default() };
        assert_eq!(title(&session("/clear", "Add a login page")), "Add a login page");
        assert_eq!(title(&session("/clear", "/clear")), "Session abcdef12");
        assert_eq!(title(&session("", "")), "Session abcdef12");
        assert_eq!(title(&session("Fix the build\nand test", "")), "Fix the build");
        assert_eq!(session("", "").display_title(), "Session abcdef12");
    }

    #[test]
    fn names_model_versions() {
        assert_eq!(model_version("claude-opus-5-5"), "Opus 5.5");
        assert_eq!(model_version("claude-sonnet-4-5-20250929"), "Sonnet 4.5");
        assert_eq!(model_version("claude-fable-5"), "Fable 5");
        assert_eq!(model_version("custom"), "custom");
        assert_eq!(model_version(""), "");
    }

    #[test]
    fn summarizes_attachment_only_prompts() {
        assert_eq!(prompt_summary("hi\n\n/home/user/.ent/uploads/20260101-000000-abcdef/a.png"), "hi");
        assert_eq!(prompt_summary("/home/user/.ent/uploads/20260101-000000-abcdef/a.png"), "📎 a.png");
    }

    fn session(id: &str, parent: &str) -> Session {
        Session { id: id.into(), sandbox_id: "s".into(), parent_id: parent.into(), ..Default::default() }
    }

    #[test]
    fn nests_children_under_their_root() {
        let list = [session("a", ""), session("b", "a"), session("c", "b"), session("d", "")];
        let refs: Vec<&Session> = list.iter().collect();
        let found = families(&refs);
        assert_eq!(found.len(), 2);
        assert_eq!(found[0].root.id, "a");
        assert_eq!(found[0].members.len(), 2);
        assert_eq!(found[1].root.id, "d");
    }
}
