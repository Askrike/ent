pub fn plain_text(source: &str) -> String {
    let normalized = source.replace("\r\n", "\n").replace('\r', "\n");
    let lines: Vec<&str> = normalized.split('\n').collect();
    let mut words: Vec<String> = Vec::new();
    for (index, line) in lines.iter().enumerate() {
        let next = lines.get(index + 1).copied().unwrap_or("");
        if is_fence(line) || is_rule(line) || is_table_separator(line) || is_table_separator(next) {
            continue;
        }
        let line = strip_block_prefix(line);
        let line = strip_table_pipes(&line);
        let line = inline_text(&line).replace("**", "").replace("__", "").replace('`', "");
        let line = line.trim();
        if !line.is_empty() {
            words.push(line.to_string());
        }
    }
    words.join(" ")
}

pub fn preview_line(source: &str, limit: usize) -> String {
    let text = plain_text(source);
    if text.chars().count() <= limit {
        return text;
    }
    let cut: String = text.chars().take(limit).collect();
    format!("{}…", cut.trim_end())
}

pub fn session_preview(session: &crate::api::Session) -> String {
    if !session.sign_in.is_empty() {
        return format!("Sign in to {}", session.sign_in);
    }
    if session.waiting && !session.waiting_for.trim().is_empty() {
        return preview_line(&session.waiting_for, 300);
    }
    let message = preview_line(&session.last_message, 300);
    if !message.is_empty() {
        return message;
    }
    preview_line(&session.last_prompt, 300)
}

fn is_fence(line: &str) -> bool {
    let trimmed = line.trim_start();
    trimmed.starts_with("```") || trimmed.starts_with("~~~")
}

fn is_rule(line: &str) -> bool {
    let compact: String = line.chars().filter(|c| !c.is_whitespace()).collect();
    let Some(first) = compact.chars().next() else { return false };
    matches!(first, '-' | '*' | '_') && compact.len() >= 3 && compact.chars().all(|c| c == first)
}

fn is_table_separator(line: &str) -> bool {
    let trimmed = line.trim();
    let inner = trimmed.strip_prefix('|').unwrap_or(trimmed);
    if !inner.contains('|') && !trimmed.starts_with('|') {
        return false;
    }
    let cells: Vec<&str> = inner.split('|').collect();
    let mut dashes = 0;
    for (i, cell) in cells.iter().enumerate() {
        let cell = cell.trim();
        if cell.is_empty() && i == cells.len() - 1 {
            continue;
        }
        let core = cell.trim_start_matches(':').trim_end_matches(':');
        if core.is_empty() || !core.chars().all(|c| c == '-') {
            return false;
        }
        dashes += 1;
    }
    dashes > 0
}

fn strip_block_prefix(line: &str) -> String {
    let trimmed = line.trim_start();
    let hashes = trimmed.chars().take_while(|c| *c == '#').count();
    if (1..=6).contains(&hashes) && trimmed[hashes..].starts_with(char::is_whitespace) {
        return trimmed[hashes..].trim_start().to_string();
    }
    if let Some(rest) = trimmed.strip_prefix('>') {
        return rest.strip_prefix(' ').unwrap_or(rest).to_string();
    }
    for marker in ['-', '*', '+'] {
        if let Some(rest) = trimmed.strip_prefix(marker) {
            if rest.starts_with(char::is_whitespace) {
                let rest = rest.trim_start();
                for box_mark in ["[ ]", "[x]", "[X]"] {
                    if let Some(after) = rest.strip_prefix(box_mark) {
                        if after.starts_with(char::is_whitespace) {
                            return after.trim_start().to_string();
                        }
                    }
                }
                return rest.to_string();
            }
        }
    }
    let digits = trimmed.chars().take_while(|c| c.is_ascii_digit()).count();
    if (1..=9).contains(&digits) {
        let rest = &trimmed[digits..];
        if let Some(after) = rest.strip_prefix('.').or_else(|| rest.strip_prefix(')')) {
            if after.starts_with(char::is_whitespace) {
                return after.trim_start().to_string();
            }
        }
    }
    line.to_string()
}

fn strip_table_pipes(line: &str) -> String {
    let trimmed = line.trim();
    let line = match trimmed.strip_prefix('|').and_then(|rest| rest.strip_suffix('|')) {
        Some(inner) if trimmed.len() >= 2 => inner.to_string(),
        _ => line.to_string(),
    };
    if !line.contains('|') {
        return line;
    }
    line.split('|').map(str::trim).collect::<Vec<_>>().join(" · ")
}

fn inline_text(line: &str) -> String {
    let chars: Vec<char> = line.chars().collect();
    let mut out = String::new();
    let mut i = 0;
    while i < chars.len() {
        let c = chars[i];
        if c == '`' {
            if let Some(end) = find(&chars, i + 1, |ch| ch == '`') {
                if end > i + 1 {
                    out.extend(&chars[i + 1..end]);
                    i = end + 1;
                    continue;
                }
            }
        }
        if c == '[' {
            if let Some(close) = find(&chars, i + 1, |ch| ch == ']') {
                if chars.get(close + 1) == Some(&'(') {
                    if let Some(paren) = find(&chars, close + 2, |ch| ch == ')' || ch.is_whitespace()) {
                        if chars[paren] == ')' && paren > close + 2 && close > i + 1 {
                            let label: String = chars[i + 1..close].iter().collect();
                            out.push_str(&inline_text(&label));
                            i = paren + 1;
                            continue;
                        }
                    }
                }
            }
        }
        if (c == '*' || c == '_') && chars.get(i + 1) == Some(&c) && chars.get(i + 2).is_some_and(|n| !n.is_whitespace()) {
            if let Some(end) = (i + 3..chars.len().saturating_sub(1)).find(|&j| chars[j] == c && chars[j + 1] == c) {
                let inner: String = chars[i + 2..end].iter().collect();
                out.push_str(&inline_text(&inner));
                i = end + 2;
                continue;
            }
        }
        if (c == '*' || c == '_') && chars.get(i + 1) != Some(&c) && chars.get(i + 1).is_some_and(|n| !n.is_whitespace() && *n != c) {
            let opens = c == '*' || i == 0 || !is_word(chars[i - 1]);
            if opens {
                if let Some(end) = find(&chars, i + 1, |ch| ch == c) {
                    let closes = c == '*' || chars.get(end + 1).is_none_or(|n| !is_word(*n));
                    if closes && end > i + 1 {
                        let inner: String = chars[i + 1..end].iter().collect();
                        out.push_str(&inline_text(&inner));
                        i = end + 1;
                        continue;
                    }
                }
            }
        }
        out.push(c);
        i += 1;
    }
    out
}

fn find(chars: &[char], from: usize, matches: impl Fn(char) -> bool) -> Option<usize> {
    (from..chars.len()).find(|&j| matches(chars[j]))
}

fn is_word(c: char) -> bool {
    c.is_alphanumeric() || c == '_'
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drops_markdown_syntax_for_one_line_previews() {
        assert_eq!(plain_text("**What you asked** is done.\n\n- Fixed `parser`\n- See [docs](https://example.com)"), "What you asked is done. Fixed parser See docs");
        assert_eq!(plain_text("## Summary\n> quoted\n1. first\n```ts\nlet x = 1\n```"), "Summary quoted first let x = 1");
        assert_eq!(plain_text("an *emphasis* and snake_case_name stay"), "an emphasis and snake_case_name stay");
        assert_eq!(plain_text("- [x] done task\n---\nafter"), "done task after");
    }

    #[test]
    fn cleans_up_markers_cut_off_by_truncation_and_tables() {
        assert_eq!(plain_text("**What yo"), "What yo");
        assert_eq!(plain_text("| a | b |\n|---|---|\n| 1 | 2 |"), "1 · 2");
        assert_eq!(plain_text("All done.\n\n| # | Step |\n|---|---|\n| 1 | Todo |"), "All done. 1 · Todo");
        assert_eq!(plain_text(""), "");
    }

    #[test]
    fn previews_are_cut_with_an_ellipsis() {
        assert_eq!(preview_line("**short**", 20), "short");
        assert_eq!(preview_line("one two three four", 7), "one two…");
    }
}
