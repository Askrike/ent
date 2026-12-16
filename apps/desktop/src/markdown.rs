use std::ops::Range;

use gpui::SharedString;
use pulldown_cmark::{CodeBlockKind, Event, HeadingLevel, Options, Parser, Tag, TagEnd};

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Span {
    Bold,
    Italic,
    Code,
    Link,
    Strike,
}

#[derive(Clone, Debug, PartialEq)]
pub enum TextKind {
    Paragraph,
    Heading(u8),
    Quote,
    Item { depth: usize, marker: SharedString },
}

#[derive(Clone, Debug)]
pub enum Block {
    Text {
        kind: TextKind,
        text: SharedString,
        spans: Vec<(Range<usize>, Span)>,
        links: Vec<(Range<usize>, String)>,
    },
    Code {
        lang: SharedString,
        text: SharedString,
    },
    Rule,
}

struct Builder {
    blocks: Vec<Block>,
    text: String,
    spans: Vec<(Range<usize>, Span)>,
    links: Vec<(Range<usize>, String)>,
    open: Vec<(usize, Span)>,
    link_open: Option<(usize, String)>,
    kind: TextKind,
    lists: Vec<Option<u64>>,
    quote: usize,
    code: Option<(String, String)>,
    table: Option<Vec<Vec<String>>>,
    cell: Option<String>,
}

impl Builder {
    fn flush(&mut self) {
        let trimmed_end = self.text.trim_end().len();
        if trimmed_end == 0 {
            self.text.clear();
            self.spans.clear();
            self.links.clear();
            return;
        }
        self.text.truncate(trimmed_end);
        let len = self.text.len();
        let spans = self
            .spans
            .drain(..)
            .filter_map(|(r, s)| {
                let r = r.start.min(len)..r.end.min(len);
                (!r.is_empty()).then_some((r, s))
            })
            .collect();
        let links = self
            .links
            .drain(..)
            .filter_map(|(r, url)| {
                let r = r.start.min(len)..r.end.min(len);
                (!r.is_empty()).then_some((r, url))
            })
            .collect();
        let (spans, links) = with_bare_urls(&self.text, spans, links);
        let kind = if self.quote > 0 && self.kind == TextKind::Paragraph {
            TextKind::Quote
        } else {
            self.kind.clone()
        };
        self.blocks.push(Block::Text {
            kind,
            text: std::mem::take(&mut self.text).into(),
            spans,
            links,
        });
        self.kind = TextKind::Paragraph;
    }

    fn push_text(&mut self, value: &str) {
        if let Some(cell) = self.cell.as_mut() {
            cell.push_str(value);
            return;
        }
        if let Some((_, code)) = self.code.as_mut() {
            code.push_str(value);
            return;
        }
        self.text.push_str(value);
    }
}

fn with_bare_urls(
    text: &str,
    mut spans: Vec<(Range<usize>, Span)>,
    mut links: Vec<(Range<usize>, String)>,
) -> (Vec<(Range<usize>, Span)>, Vec<(Range<usize>, String)>) {
    let overlaps = |a: &Range<usize>, b: &Range<usize>| a.start < b.end && b.start < a.end;
    for range in crate::selectable::find_urls(text) {
        let taken = links.iter().any(|(r, _)| overlaps(r, &range))
            || spans.iter().any(|(r, s)| *s == Span::Code && overlaps(r, &range));
        if !taken {
            spans.push((range.clone(), Span::Link));
            links.push((range.clone(), text[range].to_string()));
        }
    }
    links.sort_by_key(|(r, _)| r.start);
    (spans, links)
}

pub fn parse(source: &str) -> Vec<Block> {
    let mut b = Builder {
        blocks: Vec::new(),
        text: String::new(),
        spans: Vec::new(),
        links: Vec::new(),
        open: Vec::new(),
        link_open: None,
        kind: TextKind::Paragraph,
        lists: Vec::new(),
        quote: 0,
        code: None,
        table: None,
        cell: None,
    };
    let options = Options::ENABLE_TABLES | Options::ENABLE_STRIKETHROUGH | Options::ENABLE_TASKLISTS;
    for event in Parser::new_ext(source, options) {
        match event {
            Event::Start(tag) => match tag {
                Tag::Paragraph => {}
                Tag::Heading { level, .. } => {
                    b.flush();
                    b.kind = TextKind::Heading(match level {
                        HeadingLevel::H1 => 1,
                        HeadingLevel::H2 => 2,
                        HeadingLevel::H3 => 3,
                        _ => 4,
                    });
                }
                Tag::BlockQuote(_) => {
                    b.flush();
                    b.quote += 1;
                }
                Tag::CodeBlock(kind) => {
                    b.flush();
                    let lang = match kind {
                        CodeBlockKind::Fenced(lang) => lang.split_whitespace().next().unwrap_or("").to_string(),
                        CodeBlockKind::Indented => String::new(),
                    };
                    b.code = Some((lang, String::new()));
                }
                Tag::List(start) => {
                    b.flush();
                    b.lists.push(start);
                }
                Tag::Item => {
                    b.flush();
                    let depth = b.lists.len().saturating_sub(1);
                    let marker = match b.lists.last_mut() {
                        Some(Some(n)) => {
                            let marker = format!("{n}.");
                            *n += 1;
                            marker
                        }
                        _ => if depth % 2 == 0 { "•" } else { "◦" }.to_string(),
                    };
                    b.kind = TextKind::Item { depth, marker: marker.into() };
                }
                Tag::Emphasis => b.open.push((b.text.len(), Span::Italic)),
                Tag::Strong => b.open.push((b.text.len(), Span::Bold)),
                Tag::Strikethrough => b.open.push((b.text.len(), Span::Strike)),
                Tag::Link { dest_url, .. } => b.link_open = Some((b.text.len(), dest_url.to_string())),
                Tag::Table(_) => {
                    b.flush();
                    b.table = Some(Vec::new());
                }
                Tag::TableHead | Tag::TableRow => {
                    if let Some(table) = b.table.as_mut() {
                        table.push(Vec::new());
                    }
                }
                Tag::TableCell => b.cell = Some(String::new()),
                Tag::Image { dest_url, .. } => b.push_text(&format!("[image {dest_url}]")),
                _ => {}
            },
            Event::End(tag) => match tag {
                TagEnd::Paragraph => {
                    if !matches!(b.kind, TextKind::Item { .. }) || b.text.trim().len() > 0 {
                        b.flush();
                    }
                }
                TagEnd::Heading(_) => b.flush(),
                TagEnd::BlockQuote(_) => {
                    b.flush();
                    b.quote = b.quote.saturating_sub(1);
                }
                TagEnd::CodeBlock => {
                    if let Some((lang, text)) = b.code.take() {
                        b.blocks.push(Block::Code {
                            lang: lang.into(),
                            text: text.trim_end_matches('\n').to_string().into(),
                        });
                    }
                }
                TagEnd::List(_) => {
                    b.flush();
                    b.lists.pop();
                }
                TagEnd::Item => b.flush(),
                TagEnd::Emphasis | TagEnd::Strong | TagEnd::Strikethrough => {
                    if let Some((start, span)) = b.open.pop() {
                        let end = b.text.len();
                        b.spans.push((start..end, span));
                    }
                }
                TagEnd::Link => {
                    if let Some((start, url)) = b.link_open.take() {
                        let end = b.text.len();
                        b.spans.push((start..end, Span::Link));
                        b.links.push((start..end, url));
                    }
                }
                TagEnd::TableCell => {
                    if let (Some(cell), Some(table)) = (b.cell.take(), b.table.as_mut())
                        && let Some(row) = table.last_mut()
                    {
                        row.push(cell);
                    }
                }
                TagEnd::Table => {
                    if let Some(table) = b.table.take() {
                        b.blocks.push(Block::Code { lang: "table".into(), text: render_table(&table).into() });
                    }
                }
                _ => {}
            },
            Event::Text(text) => b.push_text(&text),
            Event::Code(code) => {
                if b.cell.is_some() || b.code.is_some() {
                    b.push_text(&code);
                } else {
                    let start = b.text.len();
                    b.text.push_str(&code);
                    let end = b.text.len();
                    b.spans.push((start..end, Span::Code));
                }
            }
            Event::SoftBreak => b.push_text(" "),
            Event::HardBreak => b.push_text("\n"),
            Event::Rule => {
                b.flush();
                b.blocks.push(Block::Rule);
            }
            Event::TaskListMarker(done) => b.push_text(if done { "☑ " } else { "☐ " }),
            Event::Html(html) | Event::InlineHtml(html) => b.push_text(&html),
            _ => {}
        }
    }
    b.flush();
    b.blocks
}

fn render_table(rows: &[Vec<String>]) -> String {
    let columns = rows.iter().map(|r| r.len()).max().unwrap_or(0);
    let mut widths = vec![0usize; columns];
    for row in rows {
        for (i, cell) in row.iter().enumerate() {
            widths[i] = widths[i].max(cell.trim().chars().count().min(48));
        }
    }
    let mut out = String::new();
    for (ix, row) in rows.iter().enumerate() {
        let cells: Vec<String> = (0..columns)
            .map(|i| {
                let cell = row.get(i).map(|c| c.trim()).unwrap_or("");
                let shown: String = cell.chars().take(48).collect();
                format!("{shown:<width$}", width = widths[i])
            })
            .collect();
        out.push_str(cells.join("  │  ").trim_end());
        out.push('\n');
        if ix == 0 && rows.len() > 1 {
            let rule: Vec<String> = widths.iter().map(|w| "─".repeat(*w)).collect();
            out.push_str(&rule.join("──┼──"));
            out.push('\n');
        }
    }
    out.trim_end().to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn links_bare_urls_outside_code() {
        let blocks = parse("Preview at https://p.example/x, and `https://code.example` and [named](https://n.example).");
        match &blocks[0] {
            Block::Text { links, spans, .. } => {
                let urls: Vec<&str> = links.iter().map(|(_, u)| u.as_str()).collect();
                assert_eq!(urls, vec!["https://p.example/x", "https://n.example"]);
                assert_eq!(spans.iter().filter(|(_, s)| *s == Span::Link).count(), 2);
            }
            other => panic!("unexpected {other:?}"),
        }
    }

    #[test]
    fn parses_common_blocks() {
        let blocks = parse("# Title\n\nSome **bold** and `code` with [a link](https://x.y).\n\n- one\n- two\n\n```rust\nfn main() {}\n```\n");
        assert!(matches!(&blocks[0], Block::Text { kind: TextKind::Heading(1), .. }));
        match &blocks[1] {
            Block::Text { text, spans, links, .. } => {
                assert_eq!(text.as_ref(), "Some bold and code with a link.");
                assert!(spans.iter().any(|(_, s)| *s == Span::Bold));
                assert_eq!(links[0].1, "https://x.y");
            }
            other => panic!("unexpected {other:?}"),
        }
        assert!(matches!(&blocks[2], Block::Text { kind: TextKind::Item { .. }, .. }));
        assert!(matches!(blocks.last(), Some(Block::Code { .. })));
    }
}
