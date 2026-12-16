use serde_json::Value;

use crate::api::SessionPrompt;

pub const MAX_QUESTION_OPTIONS: usize = 9;
pub const CONNECT_APP_TOOL: &str = "mcp__apps__connect_app";

#[derive(Clone, Copy, PartialEq, Eq, Hash, Debug)]
pub enum CardKind {
    Question,
    Login,
    Secret,
    Connect,
}

pub fn card_kind(tool: &str) -> Option<CardKind> {
    if tool == "AskUserQuestion" {
        Some(CardKind::Question)
    } else if tool.starts_with("mcp__") && tool.ends_with("__request_login") {
        Some(CardKind::Login)
    } else if tool.starts_with("mcp__") && tool.ends_with("__request_secret") {
        Some(CardKind::Secret)
    } else if tool == CONNECT_APP_TOOL {
        Some(CardKind::Connect)
    } else {
        None
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct QuestionOption {
    pub label: String,
    pub description: String,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Question {
    pub question: String,
    pub header: String,
    pub multi_select: bool,
    pub options: Vec<QuestionOption>,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Answer {
    pub selected: Vec<usize>,
    pub other: String,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Step {
    Keys(Vec<String>),
    Text(String),
}

fn parse(input: &str) -> Value {
    serde_json::from_str(input).unwrap_or(Value::Null)
}

fn text_of(value: &Value, key: &str) -> String {
    value.get(key).and_then(Value::as_str).unwrap_or_default().to_string()
}

pub fn parse_questions(input: &str) -> Vec<Question> {
    let value = parse(input);
    let Some(raw) = value.get("questions").and_then(Value::as_array) else { return Vec::new() };
    raw.iter()
        .filter_map(|item| {
            let question = item.get("question")?.as_str()?.to_string();
            let options = item
                .get("options")
                .and_then(Value::as_array)
                .map(|options| {
                    options
                        .iter()
                        .filter_map(|o| Some(QuestionOption { label: o.get("label")?.as_str()?.to_string(), description: text_of(o, "description") }))
                        .collect()
                })
                .unwrap_or_default();
            Some(Question { question, header: text_of(item, "header"), multi_select: item.get("multiSelect").and_then(Value::as_bool) == Some(true), options })
        })
        .collect()
}

pub fn parse_answers(text: &str) -> Vec<(String, String)> {
    fn quoted(chars: &[char], mut at: usize) -> Option<(String, usize)> {
        if chars.get(at) != Some(&'"') {
            return None;
        }
        at += 1;
        let mut out = String::new();
        while at < chars.len() {
            match chars[at] {
                '\\' if at + 1 < chars.len() => {
                    out.push('\\');
                    out.push(chars[at + 1]);
                    at += 2;
                }
                '"' => return Some((out, at + 1)),
                c => {
                    out.push(c);
                    at += 1;
                }
            }
        }
        None
    }
    let chars: Vec<char> = text.chars().collect();
    let mut pairs = Vec::new();
    let mut at = 0;
    while at < chars.len() {
        if chars[at] != '"' {
            at += 1;
            continue;
        }
        let Some((question, after)) = quoted(&chars, at) else { break };
        let mut next = after;
        while chars.get(next).is_some_and(|c| c.is_whitespace()) {
            next += 1;
        }
        if chars.get(next) == Some(&'=') {
            next += 1;
            while chars.get(next).is_some_and(|c| c.is_whitespace()) {
                next += 1;
            }
            if let Some((answer, end)) = quoted(&chars, next) {
                pairs.push((question, answer));
                at = end;
                continue;
            }
        }
        at = after;
    }
    pairs
}

pub fn answer_plan(questions: &[Question], answers: &[Answer]) -> Vec<Step> {
    let mut steps: Vec<Step> = Vec::new();
    let push_keys = |steps: &mut Vec<Step>, keys: Vec<String>| {
        if let Some(Step::Keys(last)) = steps.last_mut() {
            last.extend(keys);
        } else {
            steps.push(Step::Keys(keys));
        }
    };
    for (index, question) in questions.iter().enumerate() {
        let empty = Answer::default();
        let answer = answers.get(index).unwrap_or(&empty);
        let other = answer.other.trim();
        if question.multi_select {
            let mut selected = answer.selected.clone();
            selected.sort_unstable();
            push_keys(&mut steps, selected.into_iter().map(|o| (o + 1).to_string()).collect());
            push_keys(&mut steps, vec!["Right".into()]);
        } else if !other.is_empty() {
            push_keys(&mut steps, vec![(question.options.len() + 1).to_string()]);
            steps.push(Step::Text(other.to_string()));
        } else {
            push_keys(&mut steps, vec![(answer.selected.first().copied().unwrap_or(0) + 1).to_string()]);
        }
    }
    if questions.len() > 1 || questions.iter().any(|q| q.multi_select) {
        push_keys(&mut steps, vec!["1".into()]);
    }
    steps
}

pub fn answer_complete(question: &Question, answer: Option<&Answer>) -> bool {
    let Some(answer) = answer else { return false };
    if question.multi_select {
        return !answer.selected.is_empty();
    }
    !answer.selected.is_empty() || !answer.other.trim().is_empty()
}

pub fn answer_summary(questions: &[Question], answers: &[Answer]) -> Vec<(String, String)> {
    questions
        .iter()
        .enumerate()
        .map(|(index, question)| {
            let empty = Answer::default();
            let answer = answers.get(index).unwrap_or(&empty);
            let other = answer.other.trim();
            let mut selected = answer.selected.clone();
            selected.sort_unstable();
            let chosen: Vec<String> = selected.into_iter().filter_map(|o| question.options.get(o).map(|o| o.label.clone())).filter(|l| !l.is_empty()).collect();
            let shown = if !question.multi_select && !other.is_empty() { other.to_string() } else { chosen.join(", ") };
            (question.question.clone(), shown)
        })
        .collect()
}

pub fn prompt_signature(prompt: Option<&SessionPrompt>) -> String {
    let Some(prompt) = prompt else { return String::new() };
    if !prompt.options.is_empty() {
        let mut parts = vec![prompt.title.clone(), prompt.question.clone()];
        parts.extend(prompt.options.iter().map(|o| o.label.clone()));
        return parts.join("\n");
    }
    if prompt.input {
        return ["input", &prompt.title, &prompt.question, &prompt.problem].join("\n");
    }
    if !prompt.screen.is_empty() {
        let mut parts = vec!["screen".to_string()];
        parts.extend(prompt.screen.iter().cloned());
        return parts.join("\n");
    }
    String::new()
}

pub fn sign_in_link(links: &[String]) -> Option<String> {
    links
        .iter()
        .find(|link| {
            let lower = link.to_ascii_lowercase();
            ["?redirect_uri=http%3a%2f%2flocalhost", "&redirect_uri=http%3a%2f%2flocalhost", "?redirect_uri=http%3a%2f%2f127.0.0.1", "&redirect_uri=http%3a%2f%2f127.0.0.1", "?redirect_uri=https%3a%2f%2flocalhost", "&redirect_uri=https%3a%2f%2flocalhost", "?redirect_uri=https%3a%2f%2f127.0.0.1", "&redirect_uri=https%3a%2f%2f127.0.0.1"]
                .iter()
                .any(|needle| lower.contains(needle))
        })
        .cloned()
}

pub fn shorten_path(path: &str) -> String {
    if let Some(rest) = path.strip_prefix("/home/") {
        let end = rest.find('/').unwrap_or(rest.len());
        return format!("~{}", &rest[end..]);
    }
    path.to_string()
}

fn one_line(value: &str, max: usize) -> String {
    let line = value.split_whitespace().collect::<Vec<_>>().join(" ");
    if line.chars().count() > max {
        format!("{}…", line.chars().take(max - 1).collect::<String>())
    } else {
        line
    }
}

pub fn tool_summary(input: &str) -> String {
    let value = parse(input);
    if value.is_null() {
        return one_line(input, 160);
    }
    let Some(record) = value.as_object() else { return one_line(&value.to_string(), 160) };
    for key in ["command", "file_path", "path", "notebook_path", "pattern", "url", "query", "description", "prompt", "skill", "subject", "content"] {
        if let Some(text) = record.get(key).and_then(Value::as_str).filter(|t| !t.trim().is_empty()) {
            return one_line(&if key.ends_with("path") { shorten_path(text) } else { text.to_string() }, 160);
        }
    }
    record.values().find_map(|v| v.as_str().filter(|t| !t.trim().is_empty()).map(|t| one_line(t, 160))).unwrap_or_else(|| one_line(&value.to_string(), 160))
}

pub fn tool_command(input: &str) -> String {
    text_of(&parse(input), "command")
}

pub fn tool_label(tool: &str) -> String {
    let Some(rest) = tool.strip_prefix("mcp__") else { return tool.to_string() };
    let Some((server, name)) = rest.split_once("__") else { return tool.to_string() };
    let shown = if ["ent", "plugin_ent_ent"].contains(&server) { "ent" } else { server };
    match name.strip_prefix(&format!("{server}_")) {
        Some(rest) => format!("{shown} {rest}"),
        None => format!("{shown} {name}"),
    }
}

pub fn running_phrase(tool: &str, input: &str) -> String {
    let value = parse(input);
    let path = ["file_path", "path", "notebook_path"].iter().find_map(|k| value.get(*k).and_then(Value::as_str)).map(shorten_path).unwrap_or_default();
    let name = path.rsplit('/').next().filter(|n| !n.is_empty()).map(String::from).unwrap_or(path.clone());
    let or_file = |n: &str| if n.is_empty() { "file".to_string() } else { n.to_string() };
    let description = text_of(&value, "description");
    if tool.to_lowercase().contains("screenshot") {
        return "Taking screenshot".into();
    }
    match card_kind(tool) {
        Some(CardKind::Question) => return "Waiting for your answer".into(),
        Some(CardKind::Login) => return format!("Waiting for you to sign in to {}", Some(text_of(&value, "site")).filter(|s| !s.is_empty()).unwrap_or("a site".into())),
        Some(CardKind::Secret) => return format!("Waiting for you to paste {}", Some(text_of(&value, "name")).filter(|s| !s.is_empty()).unwrap_or("a secret".into())),
        Some(CardKind::Connect) => return format!("Waiting for you to connect {}", Some(text_of(&value, "app")).filter(|s| !s.is_empty()).unwrap_or("an app".into())),
        None => {}
    }
    match tool {
        "Bash" | "BashOutput" | "KillShell" => if description.is_empty() { "Running command".into() } else { description },
        "Edit" | "MultiEdit" | "NotebookEdit" => format!("Editing {}", or_file(&name)),
        "Write" => format!("Writing {}", or_file(&name)),
        "Read" => format!("Reading {}", or_file(&name)),
        "Grep" | "Glob" | "LS" | "ToolSearch" => format!("Searching {}", tool_summary(input)).trim().to_string(),
        "TodoWrite" => "Updating plan".into(),
        "Task" | "Agent" => if description.is_empty() { "Running subagent".into() } else { description },
        "WebFetch" | "WebSearch" => format!("Fetching {}", tool_summary(input)).trim().to_string(),
        "SendMessage" => "Sending a message".into(),
        _ => format!("Running {}", tool_label(tool)),
    }
}

pub fn site_name(site: &str) -> String {
    let host = site.trim_start_matches("https://").trim_start_matches("http://").trim_start_matches("www.");
    let host = host.split('/').next().unwrap_or_default();
    if host.is_empty() { site.to_string() } else { host.to_string() }
}

#[derive(Clone, Copy, PartialEq, Debug)]
pub enum LoginOutcome {
    SignedIn,
    Credentials,
    Declined,
    Failed,
}

pub fn moved_to_background(text: &str) -> bool {
    text.to_lowercase().contains("moved to the background")
}

pub fn login_outcome(text: &str, is_error: bool) -> LoginOutcome {
    let value = text.to_lowercase();
    if is_error {
        return LoginOutcome::Failed;
    }
    if ["declin", "dismiss", "cancel"].iter().any(|w| value.contains(w)) {
        return LoginOutcome::Declined;
    }
    if ["fill_secret", "saved login", "login ready", "login is ready", "credentials"].iter().any(|w| value.contains(w)) {
        return LoginOutcome::Credentials;
    }
    if (value.contains("signed in") || value.contains("cookies")) && !["not signed in", "could not", "failed"].iter().any(|w| value.contains(w)) {
        return LoginOutcome::SignedIn;
    }
    LoginOutcome::Failed
}

pub fn input_field(input: &str, key: &str) -> String {
    text_of(&parse(input), key).trim().to_string()
}

pub fn secret_name_problem(name: &str) -> Option<&'static str> {
    if name.is_empty() {
        return Some("Give it a name");
    }
    let first_ok = name.chars().next().is_some_and(|c| c.is_ascii_alphabetic() || c == '_');
    if !first_ok || !name.chars().all(|c| c.is_ascii_alphanumeric() || c == '_') {
        return Some("Letters, digits and _, not starting with a digit");
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    fn single() -> Question {
        Question {
            question: "Pet?".into(),
            header: String::new(),
            multi_select: false,
            options: vec![QuestionOption { label: "Cat".into(), description: String::new() }, QuestionOption { label: "Dog".into(), description: String::new() }],
        }
    }

    fn multi() -> Question {
        Question { multi_select: true, question: "Toys?".into(), ..single() }
    }

    fn keys(list: &[&str]) -> Step {
        Step::Keys(list.iter().map(|k| k.to_string()).collect())
    }

    #[test]
    fn plans_answers_like_the_web() {
        assert_eq!(answer_plan(&[single()], &[Answer { selected: vec![1], other: String::new() }]), vec![keys(&["2"])]);
        assert_eq!(answer_plan(&[single()], &[Answer { selected: vec![], other: " hamster ".into() }]), vec![keys(&["3"]), Step::Text("hamster".into())]);
        assert_eq!(
            answer_plan(&[single(), multi()], &[Answer { selected: vec![0], other: String::new() }, Answer { selected: vec![1, 0], other: String::new() }]),
            vec![keys(&["1", "1", "2", "Right", "1"])]
        );
        assert_eq!(answer_plan(&[multi()], &[Answer { selected: vec![1], other: String::new() }]), vec![keys(&["2", "Right", "1"])]);
    }

    #[test]
    fn checks_and_summarises_answers() {
        assert!(!answer_complete(&single(), None));
        assert!(!answer_complete(&single(), Some(&Answer { selected: vec![], other: "  ".into() })));
        assert!(answer_complete(&single(), Some(&Answer { selected: vec![], other: "x".into() })));
        assert!(answer_complete(&multi(), Some(&Answer { selected: vec![0], other: String::new() })));
        assert_eq!(
            answer_summary(&[single(), multi()], &[Answer { selected: vec![1], other: String::new() }, Answer { selected: vec![1, 0], other: String::new() }]),
            vec![("Pet?".to_string(), "Dog".to_string()), ("Toys?".to_string(), "Cat, Dog".to_string())]
        );
    }

    #[test]
    fn reads_questions_and_answers() {
        let questions = parse_questions(r#"{"questions":[{"question":"Which db?","header":"DB","multiSelect":true,"options":[{"label":"SQLite","description":"small"}]}]}"#);
        assert_eq!(questions.len(), 1);
        assert!(questions[0].multi_select);
        assert_eq!(questions[0].options[0].description, "small");
        assert!(parse_questions(r#"{"questions":"#).is_empty());
        assert_eq!(
            parse_answers(r#"User has answered your questions: "Which db?"="SQLite", "Name?"="a \"b\"". You can now continue."#),
            vec![("Which db?".to_string(), "SQLite".to_string()), ("Name?".to_string(), r#"a \"b\""#.to_string())]
        );
    }

    #[test]
    fn names_card_tools_and_phrases() {
        assert_eq!(card_kind("AskUserQuestion"), Some(CardKind::Question));
        assert_eq!(card_kind("mcp__plugin_ent_ent__request_login"), Some(CardKind::Login));
        assert_eq!(card_kind("mcp__ent__request_secret"), Some(CardKind::Secret));
        assert_eq!(card_kind(CONNECT_APP_TOOL), Some(CardKind::Connect));
        assert_eq!(card_kind("Bash"), None);
        assert_eq!(running_phrase("Bash", r#"{"command":"ls","description":"List files"}"#), "List files");
        assert_eq!(running_phrase("Edit", r#"{"file_path":"/home/user/a/b.rs"}"#), "Editing b.rs");
        assert_eq!(running_phrase("mcp__ent__exec", "{}"), "Running ent exec");
        assert_eq!(login_outcome("You declined", false), LoginOutcome::Declined);
        assert_eq!(login_outcome("Signed in with cookies", false), LoginOutcome::SignedIn);
        assert_eq!(secret_name_problem("1KEY"), Some("Letters, digits and _, not starting with a digit"));
        assert_eq!(secret_name_problem(""), Some("Give it a name"));
        assert_eq!(secret_name_problem("OPENAI_API_KEY"), None);
        assert!(sign_in_link(&["https://x.com/auth?redirect_uri=http%3A%2F%2Flocalhost%3A5000".to_string()]).is_some());
    }
}
