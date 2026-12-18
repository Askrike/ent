use serde_json::Value;

use crate::api::{SessionEvent, SessionPrompt};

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

pub fn typed_answer_calls(prompt: &SessionPrompt, text: &str, expect: Option<Value>) -> Vec<(&'static str, Value)> {
    let typed_keys = prompt.options.iter().find(|o| o.typed()).map(|o| o.keys()).unwrap_or_default();
    if typed_keys.is_empty() {
        let body = match expect {
            Some(expect) => serde_json::json!({ "text": text, "expect": expect }),
            None => serde_json::json!({ "text": text }),
        };
        return vec![("input", body)];
    }
    let keys = match expect {
        Some(expect) => serde_json::json!({ "keys": typed_keys, "expect": expect }),
        None => serde_json::json!({ "keys": typed_keys }),
    };
    vec![("keys", keys), ("input", serde_json::json!({ "text": text }))]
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

pub const PLAN_TOOL: &str = "ExitPlanMode";

fn is_plan_file(path: &str) -> bool {
    let Some((dir, file)) = path.rsplit_once('/') else { return false };
    dir.ends_with("/.claude/plans") && file.len() > 3 && file.ends_with(".md")
}

pub fn proposed_plan(tool: &SessionEvent, events: &[SessionEvent]) -> String {
    if tool.tool != PLAN_TOOL {
        return String::new();
    }
    let given = input_field(&tool.input, "plan");
    if !given.is_empty() {
        return given;
    }
    let mut plan: Option<String> = None;
    for event in events {
        if event.kind != "tool_use" || (event.tool != "Write" && event.tool != "Edit") {
            continue;
        }
        let fields = parse(&event.input);
        if !fields.get("file_path").and_then(Value::as_str).is_some_and(is_plan_file) {
            continue;
        }
        if event.tool == "Write" {
            plan = fields.get("content").and_then(Value::as_str).map(String::from);
            continue;
        }
        let (Some(known), Some(old), Some(new)) = (plan.as_ref(), fields.get("old_string").and_then(Value::as_str), fields.get("new_string").and_then(Value::as_str)) else { continue };
        let every = fields.get("replace_all").and_then(Value::as_bool).unwrap_or(false);
        plan = Some(if every { known.replace(old, new) } else { known.replacen(old, new, 1) });
    }
    plan.map(|p| p.trim().to_string()).unwrap_or_default()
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

    fn tool_use(tool: &str, input: serde_json::Value) -> SessionEvent {
        SessionEvent { kind: "tool_use".into(), tool: tool.into(), input: input.to_string(), ..Default::default() }
    }

    fn option(key: &str, label: &str) -> crate::api::PromptOption {
        crate::api::PromptOption { key: key.into(), label: label.into(), ..Default::default() }
    }

    #[test]
    fn plan_feedback_picks_tell_claude_what_to_change_before_typing_like_the_web() {
        let prompt = SessionPrompt {
            title: "Ready to code?".into(),
            options: vec![option("1", "Yes, and auto-accept edits"), option("2", "Yes, and manually approve edits"), option("3", "Tell Claude what to change")],
            ..Default::default()
        };
        let expect = serde_json::json!({"title": "Ready to code?", "question": "", "options": ["a"]});
        let calls = typed_answer_calls(&prompt, "Name it biggest.py.", Some(expect.clone()));
        assert_eq!(calls, vec![
            ("keys", serde_json::json!({"keys": ["3"], "expect": expect})),
            ("input", serde_json::json!({"text": "Name it biggest.py."})),
        ]);
    }

    #[test]
    fn question_type_something_else_uses_its_own_keys() {
        let mut other = option("", "Type something else");
        other.keys = Some(vec!["Down".into(), "Down".into()]);
        let prompt = SessionPrompt { options: vec![option("1", "Apple"), other], ..Default::default() };
        let calls = typed_answer_calls(&prompt, "banana", None);
        assert_eq!(calls, vec![
            ("keys", serde_json::json!({"keys": ["Down", "Down"]})),
            ("input", serde_json::json!({"text": "banana"})),
        ]);
    }

    #[test]
    fn typed_text_without_a_typed_option_goes_straight_in_with_the_shown_question() {
        let prompt = SessionPrompt { options: vec![option("1", "Yes"), option("2", "No")], ..Default::default() };
        let expect = serde_json::json!({"title": "t"});
        assert_eq!(typed_answer_calls(&prompt, "hi", Some(expect.clone())), vec![("input", serde_json::json!({"text": "hi", "expect": expect}))]);
    }

    #[test]
    fn reads_the_plan_claude_wrote_and_edited_like_the_web() {
        let file = "/home/user/.claude/plans/daily-weather.md";
        let events = vec![
            tool_use("Write", serde_json::json!({"file_path": "/home/user/notes.md", "content": "not a plan"})),
            tool_use("Write", serde_json::json!({"file_path": file, "content": "# Plan\n\n1. Fetch\n2. Log\n"})),
            tool_use("Edit", serde_json::json!({"file_path": file, "old_string": "2. Log", "new_string": "2. Log daily"})),
        ];
        assert_eq!(proposed_plan(&tool_use(PLAN_TOOL, serde_json::json!({})), &events), "# Plan\n\n1. Fetch\n2. Log daily");
        assert_eq!(proposed_plan(&tool_use(PLAN_TOOL, serde_json::json!({"plan": " Given "})), &events), "Given");
        assert_eq!(proposed_plan(&tool_use("Bash", serde_json::json!({})), &events), "");
        assert_eq!(proposed_plan(&tool_use(PLAN_TOOL, serde_json::json!({})), &events[..1]), "");
    }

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
        assert_eq!(parse_answers(r#"User answered: "Color?"="Green", "Size?"="L""#), vec![("Color?".to_string(), "Green".to_string()), ("Size?".to_string(), "L".to_string())]);
    }

    #[test]
    fn names_card_tools_and_phrases() {
        assert_eq!(card_kind("AskUserQuestion"), Some(CardKind::Question));
        assert_eq!(card_kind("mcp__plugin_ent_ent__request_login"), Some(CardKind::Login));
        assert_eq!(card_kind("mcp__ent__request_secret"), Some(CardKind::Secret));
        assert_eq!(card_kind(CONNECT_APP_TOOL), Some(CardKind::Connect));
        assert_eq!(card_kind("Bash"), None);
        assert_eq!(login_outcome("You declined", false), LoginOutcome::Declined);
        assert_eq!(login_outcome("Signed in with cookies", false), LoginOutcome::SignedIn);
        assert_eq!(secret_name_problem("1KEY"), Some("Letters, digits and _, not starting with a digit"));
        assert_eq!(secret_name_problem(""), Some("Give it a name"));
        assert_eq!(secret_name_problem("OPENAI_API_KEY"), None);
        assert!(sign_in_link(&["https://x.com/auth?redirect_uri=http%3A%2F%2Flocalhost%3A5000".to_string()]).is_some());
    }
}
