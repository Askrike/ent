use serde_json::{Map, Value};

use crate::ui::Icon;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum ToolKind {
    Bash,
    Screenshot,
    Edit,
    Write,
    Read,
    Search,
    Todo,
    Question,
    Login,
    Connect,
    Secret,
    Report,
    Agent,
    Web,
    Message,
    Other,
}

const ENT_SERVERS: [&str; 2] = ["ent", "plugin_ent_ent"];
const CONNECT_APP_TOOL: &str = "mcp__apps__connect_app";

fn mcp_parts(tool: &str) -> Option<(&str, &str)> {
    let rest = tool.strip_prefix("mcp__")?;
    let split = rest.find("__")?;
    let (server, name) = (&rest[..split], &rest[split + 2..]);
    (!server.is_empty() && !name.is_empty()).then_some((server, name))
}

pub fn is_ent_tool(tool: &str, name: Option<&str>) -> bool {
    match mcp_parts(tool) {
        Some((server, tool_name)) => ENT_SERVERS.contains(&server) && name.is_none_or(|n| n == tool_name),
        None => false,
    }
}

pub fn is_routine_tool(tool: &str) -> bool {
    is_ent_tool(tool, None) && (tool.ends_with("__schedule") || tool.ends_with("__create_routine"))
}

pub fn tool_kind(tool: &str) -> ToolKind {
    if tool.to_lowercase().contains("screenshot") {
        return ToolKind::Screenshot;
    }
    if tool.ends_with("__request_login") && tool.starts_with("mcp__") {
        return ToolKind::Login;
    }
    if tool.ends_with("__request_secret") && tool.starts_with("mcp__") {
        return ToolKind::Secret;
    }
    if tool == CONNECT_APP_TOOL {
        return ToolKind::Connect;
    }
    if is_ent_tool(tool, Some("report_run")) {
        return ToolKind::Report;
    }
    match tool {
        "Bash" | "BashOutput" | "KillShell" => ToolKind::Bash,
        "Edit" | "MultiEdit" | "NotebookEdit" => ToolKind::Edit,
        "Write" => ToolKind::Write,
        "Read" => ToolKind::Read,
        "Grep" | "Glob" | "LS" | "ToolSearch" => ToolKind::Search,
        "TodoWrite" => ToolKind::Todo,
        "AskUserQuestion" => ToolKind::Question,
        "Task" | "Agent" => ToolKind::Agent,
        "WebFetch" | "WebSearch" => ToolKind::Web,
        "SendMessage" => ToolKind::Message,
        _ => ToolKind::Other,
    }
}

pub fn kind_icon(kind: ToolKind) -> Icon {
    match kind {
        ToolKind::Bash => Icon::Terminal,
        ToolKind::Screenshot => Icon::Monitor,
        ToolKind::Edit | ToolKind::Write => Icon::FilePen,
        ToolKind::Read => Icon::FileText,
        ToolKind::Search => Icon::Search,
        ToolKind::Todo | ToolKind::Report => Icon::ListChecks,
        ToolKind::Question => Icon::Help,
        ToolKind::Login | ToolKind::Secret => Icon::Key,
        ToolKind::Connect => Icon::Plug,
        ToolKind::Agent => Icon::Bot,
        ToolKind::Web => Icon::Globe,
        ToolKind::Message => Icon::Message,
        ToolKind::Other => Icon::Wrench,
    }
}

pub fn groupable(tool: &str) -> bool {
    let kind = tool_kind(tool);
    !matches!(kind, ToolKind::Question | ToolKind::Todo | ToolKind::Login | ToolKind::Connect | ToolKind::Secret) && !is_routine_tool(tool)
}

pub fn shorten_path(path: &str) -> String {
    if let Some(rest) = path.strip_prefix("/home/") {
        let end = rest.find('/').unwrap_or(rest.len());
        if end > 0 {
            return format!("~{}", &rest[end..]);
        }
    }
    path.to_string()
}

pub fn one_line(value: &str, max: usize) -> String {
    let line = value.split_whitespace().collect::<Vec<_>>().join(" ");
    if line.chars().count() > max {
        let cut: String = line.chars().take(max - 1).collect();
        format!("{cut}…")
    } else {
        line
    }
}

pub fn parse_input(input: &str) -> Option<Value> {
    if input.is_empty() {
        return None;
    }
    Some(serde_json::from_str(input).unwrap_or_else(|_| Value::String(input.to_string())))
}

fn record(input: &str) -> Option<Map<String, Value>> {
    match parse_input(input)? {
        Value::Object(map) => Some(map),
        _ => None,
    }
}

fn string_field(input: &str, key: &str) -> String {
    record(input).and_then(|r| r.get(key).and_then(|v| v.as_str()).map(String::from)).unwrap_or_default()
}

const SUMMARY_KEYS: [&str; 12] = ["command", "file_path", "path", "notebook_path", "pattern", "url", "query", "description", "prompt", "skill", "subject", "content"];

pub fn tool_summary(input: &str) -> String {
    let Some(parsed) = parse_input(input) else { return String::new() };
    match parsed {
        Value::Null => String::new(),
        Value::String(s) => one_line(&s, 160),
        Value::Object(map) => {
            for key in SUMMARY_KEYS {
                if let Some(Value::String(value)) = map.get(key)
                    && !value.trim().is_empty()
                {
                    return one_line(&if key.ends_with("path") { shorten_path(value) } else { value.clone() }, 160);
                }
            }
            for value in map.values() {
                if let Value::String(value) = value
                    && !value.trim().is_empty()
                {
                    return one_line(value, 160);
                }
            }
            one_line(&Value::Object(map).to_string(), 160)
        }
        other => one_line(&other.to_string(), 160),
    }
}

pub fn pretty_input(input: &str) -> String {
    match parse_input(input) {
        None => String::new(),
        Some(Value::String(s)) => s,
        Some(value) => serde_json::to_string_pretty(&value).unwrap_or_default(),
    }
}

pub fn tool_path(input: &str) -> String {
    let Some(map) = record(input) else { return String::new() };
    for key in ["file_path", "path", "notebook_path"] {
        if let Some(Value::String(value)) = map.get(key) {
            return shorten_path(value);
        }
    }
    String::new()
}

pub fn tool_command(input: &str) -> String {
    string_field(input, "command")
}

pub fn tool_description(input: &str) -> String {
    string_field(input, "description")
}

fn tool_search_phrase(input: &str, active: bool) -> String {
    let query = tool_summary(input);
    let Some(selected) = query.strip_prefix("select:") else {
        let verb = if active { "Looking for tools" } else { "Looked for tools" };
        return if query.is_empty() { verb.to_string() } else { format!("{verb}: {query}") };
    };
    let names: Vec<String> = selected
        .split(',')
        .map(str::trim)
        .filter(|n| !n.is_empty())
        .map(|name| mcp_parts(name).map(|(_, n)| n.to_string()).unwrap_or_else(|| name.to_string()))
        .collect();
    format!("{} {} {}", if active { "Loading" } else { "Loaded" }, if names.len() == 1 { "tool" } else { "tools" }, names.join(", "))
}

fn message_recipient(input: &str) -> String {
    let to = string_field(input, "to");
    if to.is_empty() {
        String::new()
    } else if to.starts_with("uds:") {
        "another session".into()
    } else {
        without_peer_ref(&one_line(&to, 160)).to_string()
    }
}

fn without_peer_ref(name: &str) -> &str {
    match name.rsplit_once(" [") {
        Some((title, rest)) if rest.strip_suffix(']').is_some_and(|digits| !digits.is_empty() && digits.chars().all(|c| c.is_ascii_digit())) => title.trim_end(),
        _ => name,
    }
}

pub fn reported_outcome(input: &str) -> &'static str {
    if string_field(input, "outcome") == "fail" { "failed" } else { "passed" }
}

pub fn reported_summary(input: &str) -> String {
    one_line(&string_field(input, "summary"), 160)
}

pub fn tool_label(tool: &str) -> String {
    if tool.is_empty() {
        return "Tool".into();
    }
    if tool != CONNECT_APP_TOOL
        && let Some(rest) = tool.strip_prefix("mcp__apps__")
        && let Some(split) = rest.find('_')
        && rest[..split].chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
    {
        let prefix = &rest[..split];
        let mut chars = prefix.chars();
        let title = chars.next().map(|c| c.to_uppercase().collect::<String>() + chars.as_str()).unwrap_or_default();
        return format!("{title} · {}", &rest[split + 1..]);
    }
    let Some((server, name)) = mcp_parts(tool) else { return tool.to_string() };
    let shown = if ENT_SERVERS.contains(&server) { "ent" } else { server };
    match name.strip_prefix(&format!("{server}_")) {
        Some(rest) => format!("{shown} {rest}"),
        None => format!("{shown} {name}"),
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum Status {
    Error,
    Done,
    Running,
    Idle,
}

pub fn tool_phrase(tool: &str, input: &str, status: Status) -> String {
    let active = status == Status::Running;
    let path = tool_path(input);
    let name = path.rsplit('/').next().filter(|n| !n.is_empty()).map(String::from).unwrap_or(path.clone());
    let or_file = if name.is_empty() { "file".to_string() } else { name };
    let pick = |running: &str, done: &str| if active { running.to_string() } else { done.to_string() };
    if tool == "ExitPlanMode" {
        return pick("Waiting for you to approve the plan", "Proposed a plan");
    }
    if let Some(phrase) = own_login_phrase(tool, input, active) {
        return phrase;
    }
    if is_routine_tool(tool) {
        return if tool.ends_with("__schedule") { pick("Setting a reminder", "Set a reminder") } else { pick("Making a routine", "Made a routine") };
    }
    match tool_kind(tool) {
        ToolKind::Screenshot => pick("Taking screenshot", "Took screenshot"),
        ToolKind::Bash => {
            let description = tool_description(input);
            if description.is_empty() { pick("Running command", "Ran command") } else { description }
        }
        ToolKind::Edit => format!("{} {or_file}", if active { "Editing" } else { "Edited" }),
        ToolKind::Write => format!("{} {or_file}", if active { "Writing" } else { "Wrote" }),
        ToolKind::Read => format!("{} {or_file}", if active { "Reading" } else { "Read" }),
        ToolKind::Search => {
            if tool == "ToolSearch" {
                return tool_search_phrase(input, active);
            }
            format!("{} {}", if active { "Searching" } else { "Searched" }, tool_summary(input)).trim().to_string()
        }
        ToolKind::Todo => pick("Updating plan", "Updated plan"),
        ToolKind::Question => pick("Waiting for your answer", "Asked a question"),
        ToolKind::Login => {
            let site = string_field(input, "site");
            let site = if site.is_empty() { "a site".to_string() } else { site };
            if active { format!("Waiting for you to sign in to {site}") } else { format!("Asked you to sign in to {site}") }
        }
        ToolKind::Secret => {
            let name = string_field(input, "name").trim().to_string();
            let name = if name.is_empty() { "a secret".to_string() } else { name };
            if active { format!("Waiting for you to paste {name}") } else { format!("Asked you for {name}") }
        }
        ToolKind::Connect => {
            let app = string_field(input, "app").trim().to_string();
            let app = if app.is_empty() { "an app".to_string() } else { app };
            if active { format!("Waiting for you to connect {app}") } else { format!("Asked you to connect {app}") }
        }
        ToolKind::Report => format!("{} the run as {}", if active { "Reporting" } else { "Reported" }, reported_outcome(input)),
        ToolKind::Agent => {
            let description = tool_description(input);
            if description.is_empty() { pick("Running subagent", "Ran subagent") } else { description }
        }
        ToolKind::Web => format!("{} {}", if active { "Fetching" } else { "Fetched" }, tool_summary(input)).trim().to_string(),
        ToolKind::Message => {
            let to = message_recipient(input);
            if status == Status::Error {
                return format!("Could not send a message to {}", if to.is_empty() { "another session" } else { &to });
            }
            if to.is_empty() { pick("Sending a message", "Sent a message") } else { format!("{} a message to {to}", if active { "Sending" } else { "Sent" }) }
        }
        ToolKind::Other => format!("{} {}", if active { "Running" } else { "Ran" }, tool_label(tool)),
    }
}

fn own_login_phrase(tool: &str, input: &str, active: bool) -> Option<String> {
    let site = string_field(input, "site");
    let for_site = if site.is_empty() { String::new() } else { format!(" for {site}") };
    if is_ent_tool(tool, Some("create_login")) {
        return Some(format!("{} a login{for_site}", if active { "Creating" } else { "Created" }));
    }
    if is_ent_tool(tool, Some("save_login")) {
        return Some(format!("{} a login{for_site}", if active { "Saving" } else { "Saved" }));
    }
    is_ent_tool(tool, Some("fill_secret")).then(|| if active { "Typing a saved login" } else { "Typed a saved login" }.to_string())
}

pub fn tool_detail(tool: &str, input: &str, phrase: &str) -> String {
    let detail = match tool_kind(tool) {
        ToolKind::Bash => tool_command(input).split_whitespace().collect::<Vec<_>>().join(" "),
        ToolKind::Report => reported_summary(input),
        ToolKind::Edit | ToolKind::Write | ToolKind::Read => tool_path(input),
        _ if tool == "ToolSearch" => String::new(),
        _ => tool_summary(input),
    };
    if !detail.is_empty() && phrase.to_lowercase().contains(&detail.to_lowercase()) { String::new() } else { detail }
}

pub fn reports_failure(text: &str) -> bool {
    if !text.trim_start().starts_with("{\"success\":false") {
        return false;
    }
    serde_json::from_str::<Value>(text).ok().and_then(|v| v.get("success").cloned()) == Some(Value::Bool(false))
}

const DECLINED_TOOL_TEXT: &str = "The user doesn't want to proceed with this tool use.";

pub fn declined_by_user(text: &str) -> bool {
    text.trim_start().starts_with(DECLINED_TOOL_TEXT)
}

#[derive(Clone, Debug, PartialEq)]
pub struct PersistedOutput {
    pub size: String,
    pub path: String,
    pub preview_size: String,
    pub preview: String,
}

impl PersistedOutput {
    pub fn note(&self) -> String {
        format!("The output was {}, so Claude Code saved it to {} and showed the first {}.", self.size, self.path, self.preview_size)
    }
}

pub fn persisted_output(text: &str) -> Option<PersistedOutput> {
    let rest = text.trim().strip_prefix("<persisted-output>")?.trim_start().strip_prefix("Output too large (")?;
    let (size, rest) = rest.split_once(')')?;
    let rest = rest.strip_prefix(". Full output saved to: ")?;
    let path_end = rest.find(char::is_whitespace)?;
    let (path, rest) = rest.split_at(path_end);
    let rest = rest.trim_start().strip_prefix("Preview (first ")?;
    let (preview_size, rest) = rest.split_once(')')?;
    let body = rest.strip_prefix(":\n")?.strip_suffix("</persisted-output>")?;
    let body = body.strip_suffix('\n').unwrap_or(body);
    let preview = body.strip_suffix("\n...").unwrap_or(body);
    if size.is_empty() || path.is_empty() || preview_size.is_empty() {
        return None;
    }
    Some(PersistedOutput { size: size.into(), path: path.into(), preview_size: preview_size.into(), preview: preview.into() })
}

pub struct GroupTool<'a> {
    pub tool: &'a str,
    pub input: &'a str,
}

pub fn group_summary<'a>(tools: impl IntoIterator<Item = GroupTool<'a>>) -> String {
    let mut counts: Vec<(&'static str, usize)> = Vec::new();
    let mut bump = |label: &'static str| match counts.iter_mut().find(|(l, _)| *l == label) {
        Some((_, n)) => *n += 1,
        None => counts.push((label, 1)),
    };
    let mut verdict = String::new();
    for GroupTool { tool, input } in tools {
        let kind = tool_kind(tool);
        if kind == ToolKind::Report {
            verdict = format!("reported the run as {}", reported_outcome(input));
        } else if is_ent_tool(tool, Some("cancel_routine")) {
            bump("cancelled routine");
        } else if is_ent_tool(tool, Some("list_routines")) {
            bump("routine lookup");
        } else {
            bump(match kind {
                ToolKind::Bash => "command",
                ToolKind::Screenshot => "screenshot",
                ToolKind::Edit | ToolKind::Write => "edit",
                ToolKind::Read => "read",
                ToolKind::Search => "search",
                ToolKind::Web => "web request",
                ToolKind::Agent => "subagent",
                ToolKind::Message => "message",
                _ => "tool call",
            });
        }
    }
    let mut parts: Vec<String> = counts
        .into_iter()
        .map(|(label, n)| match label {
            "edit" => format!("{n} {}", if n == 1 { "edit" } else { "edits" }),
            "read" => format!("read {n} {}", if n == 1 { "file" } else { "files" }),
            "search" => format!("{n} {}", if n == 1 { "search" } else { "searches" }),
            "cancelled routine" => if n == 1 { "cancelled a routine".into() } else { format!("cancelled {n} routines") },
            "routine lookup" => "looked up routines".into(),
            _ => format!("{n} {label}{}", if n == 1 { "" } else { "s" }),
        })
        .collect();
    if !verdict.is_empty() {
        parts.push(verdict);
    }
    let text = parts.join(", ");
    let mut chars = text.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().collect::<String>() + chars.as_str(),
        None => "Tool calls".into(),
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum DiffKind {
    Add,
    Del,
    Same,
}

pub fn diff_lines(before: &str, after: &str) -> Vec<(DiffKind, String)> {
    let a: Vec<&str> = before.split('\n').collect();
    let b: Vec<&str> = after.split('\n').collect();
    let mut start = 0;
    while start < a.len() && start < b.len() && a[start] == b[start] {
        start += 1;
    }
    let (mut end_a, mut end_b) = (a.len(), b.len());
    while end_a > start && end_b > start && a[end_a - 1] == b[end_b - 1] {
        end_a -= 1;
        end_b -= 1;
    }
    let mut lines = Vec::new();
    for line in &a[start.saturating_sub(2)..start] {
        lines.push((DiffKind::Same, line.to_string()));
    }
    for line in &a[start..end_a] {
        lines.push((DiffKind::Del, line.to_string()));
    }
    for line in &b[start..end_b] {
        lines.push((DiffKind::Add, line.to_string()));
    }
    for line in &a[end_a..(end_a + 2).min(a.len())] {
        lines.push((DiffKind::Same, line.to_string()));
    }
    lines
}

pub fn parse_edits(tool: &str, input: &str) -> Option<Vec<(String, String)>> {
    let map = record(input)?;
    let pair = |item: &Map<String, Value>| match (item.get("old_string"), item.get("new_string")) {
        (Some(Value::String(old)), Some(Value::String(new))) => Some((old.clone(), new.clone())),
        _ => None,
    };
    if tool == "MultiEdit"
        && let Some(Value::Array(edits)) = map.get("edits")
    {
        let edits: Vec<_> = edits.iter().filter_map(|e| e.as_object().and_then(pair)).collect();
        return (!edits.is_empty()).then_some(edits);
    }
    pair(&map).map(|p| vec![p])
}

pub fn write_content(input: &str) -> Option<String> {
    record(input)?.get("content")?.as_str().map(String::from)
}

pub fn agent_prompt(input: &str) -> String {
    match record(input) {
        Some(map) => match map.get("prompt") {
            Some(Value::String(prompt)) => prompt.clone(),
            _ => pretty_input(input),
        },
        None => input.to_string(),
    }
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub enum TodoStatus {
    Pending,
    InProgress,
    Completed,
}

pub fn parse_todos(input: &str) -> Option<Vec<(String, TodoStatus)>> {
    let map = record(input)?;
    let Some(Value::Array(raw)) = map.get("todos") else { return None };
    let mut todos = Vec::new();
    for entry in raw {
        let Some(item) = entry.as_object() else { continue };
        let text = item
            .get("content")
            .and_then(|v| v.as_str())
            .or_else(|| item.get("activeForm").and_then(|v| v.as_str()))
            .unwrap_or_default();
        if text.is_empty() {
            continue;
        }
        let status = match item.get("status").and_then(|v| v.as_str()) {
            Some("completed") => TodoStatus::Completed,
            Some("in_progress") => TodoStatus::InProgress,
            _ => TodoStatus::Pending,
        };
        todos.push((text.to_string(), status));
    }
    Some(todos)
}

pub fn visible_result_text(text: &str, images: usize) -> String {
    if images == 0 {
        return text.to_string();
    }
    text.split('\n').filter(|line| line.trim() != "[image]").collect::<Vec<_>>().join("\n").trim().to_string()
}

#[derive(Clone, Debug, PartialEq)]
pub struct SentFile {
    pub dir: String,
    pub name: String,
}

fn uploaded_file(line: &str) -> Option<SentFile> {
    let rest = line.trim().strip_prefix("/home/user/.ent/uploads/")?;
    let (dir, name) = rest.split_once('/')?;
    let bytes = dir.as_bytes();
    let dir_ok = bytes.len() == 22
        && bytes[..8].iter().all(u8::is_ascii_digit)
        && bytes[8] == b'-'
        && bytes[9..15].iter().all(u8::is_ascii_digit)
        && bytes[15] == b'-'
        && bytes[16..].iter().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(b));
    let name_ok = !name.is_empty() && name.chars().all(|c| c.is_ascii_alphanumeric() || c == '.' || c == '_' || c == '-');
    (dir_ok && name_ok).then(|| SentFile { dir: dir.to_string(), name: name.to_string() })
}

pub fn split_attachments(text: &str) -> (String, Vec<SentFile>) {
    let mut lines: Vec<&str> = text.split('\n').collect();
    let mut files = Vec::new();
    while let Some(last) = lines.last() {
        let Some(file) = uploaded_file(last) else { break };
        files.insert(0, file);
        lines.pop();
    }
    if files.is_empty() { (text.to_string(), files) } else { (lines.join("\n").trim_end().to_string(), files) }
}

pub fn is_image_name(name: &str) -> bool {
    let lower = name.to_lowercase();
    [".png", ".jpg", ".jpeg", ".gif", ".webp"].iter().any(|ext| lower.ends_with(ext))
}

pub fn file_extension(name: &str) -> String {
    match name.rfind('.') {
        Some(dot) if dot > 0 && dot < name.len() - 1 => name[dot + 1..].to_uppercase().chars().take(5).collect(),
        _ => String::new(),
    }
}

const FILE_NAME_END_LENGTH: usize = 12;

pub fn file_name_parts(name: &str) -> (String, String) {
    let chars: Vec<char> = name.chars().collect();
    if chars.len() <= FILE_NAME_END_LENGTH * 2 {
        return (name.to_string(), String::new());
    }
    let extension_length = match name.rfind('.') {
        Some(dot) if dot > 0 => name[dot..].chars().count(),
        _ => 0,
    };
    let split = chars.len() - FILE_NAME_END_LENGTH.max(extension_length.min(24));
    (chars[..split].iter().collect(), chars[split..].iter().collect())
}

pub fn human_name(name: &str) -> String {
    let words = name.replace(['-', '_'], " ");
    let words = words.trim();
    let mut chars = words.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().collect::<String>() + chars.as_str(),
        None => name.to_string(),
    }
}

pub fn from_label(kind: &str, sender: &str, routine: &str) -> Option<(Icon, String)> {
    let label = match kind {
        "person" | "" => return None,
        "reminder" => "from reminder".to_string(),
        "routine" if !sender.is_empty() && sender != routine => format!("from routine · {sender}"),
        "routine" if routine.is_empty() => "from a routine".into(),
        "routine" => format!("from routine · {}", human_name(routine)),
        "slack" if sender.is_empty() => "from Slack".into(),
        "slack" => format!("from Slack · {sender}"),
        "session" | "peer" if sender.is_empty() => "Message from another session".into(),
        "session" | "peer" => format!("Message from {sender}"),
        _ if !sender.is_empty() => format!("from {sender}"),
        "api" => "from the API".into(),
        _ => return None,
    };
    let icon = match kind {
        "routine" => Icon::Repeat,
        "reminder" => Icon::Clock,
        "slack" => Icon::Slack,
        _ => Icon::CornerDownLeft,
    };
    Some((icon, label))
}

pub fn is_long_prompt(text: &str) -> bool {
    text.split('\n').count() > 14 || text.chars().count() > 1200
}

pub fn format_elapsed(seconds: i64) -> String {
    let seconds = seconds.max(0);
    if seconds < 60 {
        return format!("{seconds}s");
    }
    let minutes = seconds / 60;
    if minutes < 60 {
        return format!("{minutes}m {:02}s", seconds % 60);
    }
    format!("{}h {:02}m", minutes / 60, minutes % 60)
}

pub fn format_bytes(bytes: u64) -> String {
    if bytes < 1024 {
        format!("{bytes} B")
    } else if bytes < 1024 * 1024 {
        format!("{} KB", (bytes as f64 / 1024.).round() as u64)
    } else {
        format!("{:.1} MB", bytes as f64 / 1024. / 1024.)
    }
}

pub fn local_timestamp(time: &str) -> Option<String> {
    let seconds = crate::time::parse_rfc3339(time)?;
    let stamp = jiff::Timestamp::from_second(seconds).ok()?;
    let zoned = stamp.to_zoned(jiff::tz::TimeZone::system());
    Some(zoned.strftime("%Y-%m-%d %H:%M:%S").to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_the_end_of_a_long_file_name_apart_from_the_part_that_may_be_cut() {
        assert_eq!(file_name_parts("report.pdf"), ("report.pdf".to_string(), String::new()));
        assert_eq!(
            file_name_parts("quarterly-report-for-the-board-2026-q4-final-v2.csv"),
            ("quarterly-report-for-the-board-2026-q4-".to_string(), "final-v2.csv".to_string())
        );
        assert_eq!(
            file_name_parts("a-very-long-backup-name-from-last-night.backup-archive"),
            ("a-very-long-backup-name-from-last-night".to_string(), ".backup-archive".to_string())
        );
    }

    #[test]
    fn reads_saved_large_output_as_preview_and_path() {
        let text = "<persisted-output>\nOutput too large (340.7KB). Full output saved to: /home/user/.claude/projects/x/tool-results/b.txt\n\nPreview (first 2KB):\n1\n2\n...\n</persisted-output>";
        let persisted = persisted_output(text).unwrap();
        assert_eq!(persisted.size, "340.7KB");
        assert_eq!(persisted.path, "/home/user/.claude/projects/x/tool-results/b.txt");
        assert_eq!(persisted.preview_size, "2KB");
        assert_eq!(persisted.preview, "1\n2");
        assert_eq!(persisted_output("1\n2\n3"), None);
    }

    #[test]
    fn says_in_words_which_login_claude_created_saved_or_typed() {
        let created = r#"{"site":"example.com","username":"me"}"#;
        assert_eq!(tool_phrase("mcp__plugin_ent_ent__create_login", created, Status::Done), "Created a login for example.com");
        assert_eq!(tool_phrase("mcp__plugin_ent_ent__create_login", created, Status::Running), "Creating a login for example.com");
        assert_eq!(tool_phrase("mcp__ent__save_login", r#"{"site":"example.org"}"#, Status::Done), "Saved a login for example.org");
        assert_eq!(tool_phrase("mcp__plugin_ent_ent__fill_secret", "{}", Status::Done), "Typed a saved login");
    }

    #[test]
    fn spots_a_step_the_user_declined() {
        assert!(declined_by_user("The user doesn't want to proceed with this tool use. The tool use was rejected"));
        assert!(!declined_by_user("Exit code 1"));
    }

    #[test]
    fn phrases_match_the_web() {
        let bash = r#"{"command":"ls -la","description":"List files"}"#;
        assert_eq!(tool_phrase("Bash", bash, Status::Done), "List files");
        assert_eq!(tool_phrase("Bash", r#"{"command":"ls"}"#, Status::Running), "Running command");
        assert_eq!(tool_phrase("Edit", r#"{"file_path":"/home/user/app/foo.ts"}"#, Status::Done), "Edited foo.ts");
        assert_eq!(tool_phrase("Read", r#"{"file_path":"/home/user/x.md"}"#, Status::Running), "Reading x.md");
        assert_eq!(tool_phrase("Grep", r#"{"pattern":"TODO"}"#, Status::Done), "Searched TODO");
        assert_eq!(tool_phrase("Task", r#"{"prompt":"p"}"#, Status::Done), "Ran subagent");
        assert_eq!(tool_phrase("SendMessage", r#"{"to":"alice"}"#, Status::Done), "Sent a message to alice");
        assert_eq!(tool_phrase("SendMessage", r#"{"to":"Beta ready [331964]"}"#, Status::Done), "Sent a message to Beta ready");
        assert_eq!(tool_phrase("mcp__browser__browser_take_screenshot", "{}", Status::Done), "Took screenshot");
        assert_eq!(tool_phrase("mcp__ent__list_sandboxes", "{}", Status::Done), "Ran ent list_sandboxes");
        assert_eq!(tool_phrase("ToolSearch", r#"{"query":"select:mcp__ent__schedule"}"#, Status::Done), "Loaded tool schedule");
        assert_eq!(tool_detail("Read", r#"{"file_path":"/home/user/x.md"}"#, "Read x.md"), "~/x.md");
    }

    #[test]
    fn summarises_groups_like_the_web() {
        let tools = [("Bash", "{}"), ("Bash", "{}"), ("Bash", "{}"), ("Read", "{}"), ("Read", "{}"), ("Edit", "{}"), ("Grep", "{}"), ("Glob", "{}"), ("WebFetch", "{}"), ("Task", "{}")];
        let summary = group_summary(tools.iter().map(|(tool, input)| GroupTool { tool, input }));
        assert_eq!(summary, "3 commands, read 2 files, 1 edit, 2 searches, 1 web request, 1 subagent");
        assert!(!groupable("TodoWrite"));
        assert!(!groupable("AskUserQuestion"));
        assert!(!groupable("mcp__plugin_ent_ent__request_login"));
        assert!(!groupable("mcp__apps__connect_app"));
        assert!(!groupable("mcp__plugin_ent_ent__request_secret"));
        assert!(!groupable("mcp__plugin_ent_ent__create_routine"));
        assert_eq!(tool_phrase("mcp__plugin_ent_ent__create_routine", "{}", Status::Running), "Making a routine");
        assert_eq!(tool_phrase("mcp__plugin_ent_ent__schedule", "{}", Status::Done), "Set a reminder");
        assert!(groupable("mcp__plugin_ent_ent__list_routines"));
    }

    #[test]
    fn diffs_and_attachments() {
        let lines = diff_lines("a\nb\nc", "a\nB\nc");
        assert_eq!(lines, vec![(DiffKind::Same, "a".into()), (DiffKind::Del, "b".into()), (DiffKind::Add, "B".into()), (DiffKind::Same, "c".into())]);
        let (text, files) = split_attachments("look\n/home/user/.ent/uploads/20261216-101010-abcdef/shot.png");
        assert_eq!(text, "look");
        assert_eq!(files, vec![SentFile { dir: "20261216-101010-abcdef".into(), name: "shot.png".into() }]);
        assert_eq!(from_label("routine", "", "nightly-qa").unwrap().1, "from routine · Nightly qa");
        assert_eq!(from_label("routine", "us-routines-manual", "us-routines-manual").unwrap().1, "from routine · Us routines manual");
        assert_eq!(from_label("routine", "Nightly CI check", "check-ci").unwrap().1, "from routine · Nightly CI check");
        assert_eq!(from_label("api", "", "").unwrap().1, "from the API");
        assert_eq!(format_elapsed(75), "1m 15s");
    }
}
