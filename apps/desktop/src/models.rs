pub struct ModelOption {
    pub value: &'static str,
    family: &'static str,
    pub label: &'static str,
}

pub const MODELS: [ModelOption; 4] = [
    ModelOption { value: "claude-fable-5-2", family: "fable", label: "Fable 5.2" },
    ModelOption { value: "claude-opus-5-5", family: "opus", label: "Opus 5.5" },
    ModelOption { value: "claude-sonnet-5-5", family: "sonnet", label: "Sonnet 5.5" },
    ModelOption { value: "claude-haiku-5-5", family: "haiku", label: "Haiku 5.5" },
];

pub const ACCOUNT_DEFAULT: &str = "Claude’s default";

fn contains_word(text: &str, word: &str) -> bool {
    let text = text.to_ascii_lowercase();
    let bytes = text.as_bytes();
    text.match_indices(word).any(|(at, _)| {
        let before = at.checked_sub(1).map(|i| bytes[i]);
        let after = bytes.get(at + word.len()).copied();
        !before.is_some_and(|b| b.is_ascii_lowercase()) && !after.is_some_and(|b| b.is_ascii_lowercase())
    })
}

fn family_of(model: &str) -> Option<&'static ModelOption> {
    MODELS.iter().find(|option| contains_word(model, option.family))
}

pub fn choice(model: &str) -> String {
    if model.is_empty() {
        return String::new();
    }
    family_of(model).map(|o| o.value.to_string()).unwrap_or_else(|| model.to_string())
}

pub fn switched_to(notice: &str) -> Option<String> {
    if !notice.starts_with("Set model to") {
        return None;
    }
    family_of(notice).map(|o| o.value.to_string())
}

pub fn chosen_after_switch(notice: &str, current: &str) -> Option<Option<(String, String)>> {
    let next = switched_to(notice)?;
    Some((choice(current) != next).then(|| (next, current.to_string())))
}

pub fn label(model: &str) -> String {
    if model.is_empty() {
        return ACCOUNT_DEFAULT.to_string();
    }
    if let Some(known) = MODELS.iter().find(|o| o.value == model) {
        return known.label.to_string();
    }
    match family_of(model) {
        Some(family) if model.eq_ignore_ascii_case(family.family) => family.label.to_string(),
        Some(family) => format!("{} · {model}", family.label),
        None => model.to_string(),
    }
}

pub fn subagent_label(model: &str) -> String {
    format!("{} subagents", label(model))
}

pub fn model_values(default: &str) -> Vec<(String, String)> {
    let default = choice(default);
    let mut values: Vec<(String, String)> = MODELS
        .iter()
        .map(|o| {
            let text = if o.value == default { format!("{} (default)", o.label) } else { o.label.to_string() };
            (o.value.to_string(), text)
        })
        .collect();
    if !MODELS.iter().any(|o| o.value == default) {
        let text = if default.is_empty() { ACCOUNT_DEFAULT.to_string() } else { format!("{} (default)", label(&default)) };
        values.push((default, text));
    }
    values
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_confirmed_model_switch_moves_the_picker_and_the_latest_notice_wins() {
        assert_eq!(switched_to("Set model to Sonnet 5.5 and saved as your default for new sessions"), Some("claude-sonnet-5-5".into()));
        assert_eq!(switched_to("Kept model as Haiku 5.5"), None);
        assert_eq!(switched_to("Total cost: $0.01"), None);
        assert_eq!(chosen_after_switch("Set model to Sonnet 5.5", "claude-haiku-5-5"), Some(Some(("claude-sonnet-5-5".into(), "claude-haiku-5-5".into()))));
        assert_eq!(chosen_after_switch("Set model to Opus 5.5", "claude-opus-5-5[1m]"), Some(None));
        assert_eq!(chosen_after_switch("Interrupted", "claude-opus-5-5"), None);
    }

    #[test]
    fn aliases_map_onto_current_models() {
        assert_eq!(choice("opus"), "claude-opus-5-5");
        assert_eq!(choice("claude-sonnet-4-5-20250929"), "claude-sonnet-5-5");
        assert_eq!(choice(""), "");
        assert_eq!(choice("custom-model"), "custom-model");
        assert_eq!(choice("magnumopus"), "magnumopus");
    }

    #[test]
    fn labels_name_the_version() {
        assert_eq!(label("claude-fable-5-2"), "Fable 5.2");
        assert_eq!(label("opus"), "Opus 5.5");
        assert_eq!(label("claude-opus-4-1"), "Opus 5.5 · claude-opus-4-1");
        assert_eq!(label(""), ACCOUNT_DEFAULT);
        assert_eq!(subagent_label("claude-haiku-5-5"), "Haiku 5.5 subagents");
    }

    #[test]
    fn default_is_marked_once() {
        let values = model_values("opus");
        assert_eq!(values.len(), 4);
        assert_eq!(values[1].1, "Opus 5.5 (default)");
        let values = model_values("");
        assert_eq!(values.last().unwrap(), &(String::new(), ACCOUNT_DEFAULT.to_string()));
    }
}
