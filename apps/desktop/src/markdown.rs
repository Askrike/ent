use std::ops::Range;

use gpui::SharedString;
use pulldown_cmark::{Alignment, CodeBlockKind, Event, HeadingLevel, Options, Parser, Tag, TagEnd};

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Span {
    Bold,
    Italic,
    Code,
    Link,
}

#[derive(Clone, Debug, PartialEq)]
pub enum TextKind {
    Paragraph,
    Heading(u8),
    Quote,
    Item { depth: usize, marker: SharedString },
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Inline {
    pub text: SharedString,
    pub spans: Vec<(Range<usize>, Span)>,
    pub links: Vec<(Range<usize>, String)>,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub enum Align {
    Left,
    Center,
    Right,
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
    Table {
        header: Vec<Inline>,
        rows: Vec<Vec<Inline>>,
        align: Vec<Align>,
        weights: Vec<f32>,
    },
    FileCard {
        token: String,
        name: SharedString,
        href: String,
    },
    Session {
        sandbox: String,
        session_id: String,
        label: Option<SharedString>,
    },
    Rule,
}

#[derive(Clone, Debug, PartialEq)]
pub enum LinkTarget {
    File { token: String, name: String, href: String },
    Session { sandbox: String, session_id: String },
    LocalPort { port: u16, path: String },
    Site(String),
    External(String),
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
    table: Option<(Vec<Align>, Vec<Vec<Inline>>)>,
    outside_cell: Option<(String, Vec<(Range<usize>, Span)>, Vec<(Range<usize>, String)>)>,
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
        let inline = self.take_inline();
        let kind = if self.quote > 0 && self.kind == TextKind::Paragraph { TextKind::Quote } else { self.kind.clone() };
        self.blocks.push(Block::Text { kind, text: inline.text, spans: inline.spans, links: inline.links });
        self.kind = TextKind::Paragraph;
    }

    fn take_inline(&mut self) -> Inline {
        let len = self.text.trim_end().len();
        self.text.truncate(len);
        let clip = |r: Range<usize>| {
            let r = r.start.min(len)..r.end.min(len);
            (!r.is_empty()).then_some(r)
        };
        let spans = self.spans.drain(..).filter_map(|(r, s)| clip(r).map(|r| (r, s))).collect();
        let links = self.links.drain(..).filter_map(|(r, url)| clip(r).map(|r| (r, url))).collect();
        Inline { text: std::mem::take(&mut self.text).into(), spans, links }
    }

    fn push_text(&mut self, value: &str) {
        if let Some((_, code)) = self.code.as_mut() {
            code.push_str(value);
            return;
        }
        if self.link_open.is_some() {
            self.text.push_str(value);
            return;
        }
        let mut rest = value;
        while let Some((start, end)) = find_bare_link(rest) {
            self.text.push_str(&rest[..start]);
            let url = &rest[start..end];
            let at = self.text.len();
            self.text.push_str(&shown_link(url));
            let range = at..self.text.len();
            self.spans.push((range.clone(), Span::Link));
            self.links.push((range, url.to_string()));
            rest = &rest[end..];
        }
        self.text.push_str(rest);
    }
}

fn find_bare_link(text: &str) -> Option<(usize, usize)> {
    let mut from = 0;
    while let Some(found) = text[from..].find("http") {
        let start = from + found;
        let scheme = if text[start..].starts_with("https://") {
            8
        } else if text[start..].starts_with("http://") {
            7
        } else {
            from = start + 4;
            continue;
        };
        let body = start + scheme;
        let boundary = text[..start].chars().next_back().is_none_or(|c| !c.is_alphanumeric());
        let mut end = text[body..].find(|c: char| c.is_whitespace() || matches!(c, '<' | '>' | '(' | ')')).map(|i| body + i).unwrap_or(text.len());
        while end > body {
            let last = text[..end].chars().next_back().unwrap_or(' ');
            if matches!(last, '.' | ',' | ';' | ':' | '!' | '?' | '\'' | '"' | '`' | '*' | '_') {
                end -= last.len_utf8();
            } else {
                break;
            }
        }
        if boundary && end > body {
            return Some((start, end));
        }
        from = body;
    }
    None
}

pub fn without_preview_token(url: &str) -> Option<String> {
    let (base, query_and_hash) = url.split_once('?')?;
    let (query, hash) = match query_and_hash.split_once('#') {
        Some((q, h)) => (q, Some(h)),
        None => (query_and_hash, None),
    };
    let pairs: Vec<&str> = query.split('&').filter(|p| !p.is_empty()).collect();
    if !pairs.iter().any(|p| *p == "_ent" || p.starts_with("_ent=")) {
        return None;
    }
    let kept: Vec<&str> = pairs.into_iter().filter(|p| !(*p == "_ent" || p.starts_with("_ent="))).collect();
    let mut out = base.to_string();
    if !out.contains("://") || out.matches('/').count() < 3 {
        out.push('/');
    }
    if !kept.is_empty() {
        out.push('?');
        out.push_str(&kept.join("&"));
    }
    if let Some(hash) = hash {
        out.push('#');
        out.push_str(hash);
    }
    Some(out)
}

fn shown_link(url: &str) -> String {
    without_preview_token(url).unwrap_or_else(|| url.to_string())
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
        outside_cell: None,
    };
    for event in pulldown_cmark::TextMergeStream::new(Parser::new_ext(source, Options::ENABLE_TABLES)) {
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
                Tag::Link { dest_url, .. } | Tag::Image { dest_url, .. } => b.link_open = Some((b.text.len(), dest_url.to_string())),
                Tag::Table(alignments) => {
                    b.flush();
                    let align = alignments
                        .into_iter()
                        .map(|a| match a {
                            Alignment::Center => Align::Center,
                            Alignment::Right => Align::Right,
                            _ => Align::Left,
                        })
                        .collect();
                    b.table = Some((align, Vec::new()));
                }
                Tag::TableHead | Tag::TableRow => {
                    if let Some((_, rows)) = b.table.as_mut() {
                        rows.push(Vec::new());
                    }
                }
                Tag::TableCell => {
                    b.outside_cell = Some((std::mem::take(&mut b.text), std::mem::take(&mut b.spans), std::mem::take(&mut b.links)));
                }
                _ => {}
            },
            Event::End(tag) => match tag {
                TagEnd::Paragraph => {
                    if !matches!(b.kind, TextKind::Item { .. }) || !b.text.trim().is_empty() {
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
                        b.blocks.push(Block::Code { lang: lang.into(), text: text.trim_end_matches('\n').to_string().into() });
                    }
                }
                TagEnd::List(_) => {
                    b.flush();
                    b.lists.pop();
                }
                TagEnd::Item => b.flush(),
                TagEnd::Emphasis | TagEnd::Strong => {
                    if let Some((start, span)) = b.open.pop() {
                        let end = b.text.len();
                        b.spans.push((start..end, span));
                    }
                }
                TagEnd::Link | TagEnd::Image => {
                    if let Some((start, url)) = b.link_open.take() {
                        if b.text[start..] == url
                            && let Some(shown) = without_preview_token(&url)
                        {
                            b.text.truncate(start);
                            b.text.push_str(&shown);
                        }
                        let end = b.text.len();
                        b.spans.push((start..end, Span::Link));
                        b.links.push((start..end, url));
                    }
                }
                TagEnd::TableCell => {
                    let cell = b.take_inline();
                    if let Some((text, spans, links)) = b.outside_cell.take() {
                        b.text = text;
                        b.spans = spans;
                        b.links = links;
                    }
                    if let Some(row) = b.table.as_mut().and_then(|(_, rows)| rows.last_mut()) {
                        row.push(cell);
                    }
                }
                TagEnd::Table => {
                    if let Some((align, mut rows)) = b.table.take()
                        && !rows.is_empty()
                    {
                        let header = rows.remove(0);
                        let columns = header.len().max(1);
                        for row in rows.iter_mut() {
                            row.resize_with(columns, Inline::default);
                        }
                        let mut widths = vec![3usize; columns];
                        for row in std::iter::once(&header).chain(rows.iter()) {
                            for (i, cell) in row.iter().enumerate().take(columns) {
                                widths[i] = widths[i].max(cell.text.chars().count().min(60));
                            }
                        }
                        let total: usize = widths.iter().sum();
                        let weights = widths.iter().map(|w| *w as f32 / total.max(1) as f32).collect();
                        b.blocks.push(Block::Table { header, rows, align, weights });
                    }
                }
                _ => {}
            },
            Event::Text(text) => b.push_text(&text),
            Event::Code(code) => {
                if b.code.is_some() {
                    b.push_text(&code);
                } else {
                    let start = b.text.len();
                    b.text.push_str(&code);
                    let end = b.text.len();
                    b.spans.push((start..end, Span::Code));
                }
            }
            Event::SoftBreak => b.text.push(' '),
            Event::HardBreak => b.text.push('\n'),
            Event::Rule => {
                b.flush();
                b.blocks.push(Block::Rule);
            }
            Event::Html(html) | Event::InlineHtml(html) => b.push_text(&html),
            _ => {}
        }
    }
    b.flush();
    b.blocks
}

pub fn percent_decode(value: &str) -> Option<String> {
    let bytes = value.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' {
            let hex = value.get(i + 1..i + 3)?;
            out.push(u8::from_str_radix(hex, 16).ok()?);
            i += 3;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8(out).ok()
}

fn same_origin_path<'a>(href: &'a str, origin: &str) -> Option<&'a str> {
    if href.starts_with('/') && !href.starts_with("//") && !href.contains('\\') {
        return Some(href);
    }
    let origin = origin.trim_end_matches('/');
    if origin.is_empty() {
        return None;
    }
    let rest = href.strip_prefix(origin)?;
    if rest.is_empty() {
        return Some("/");
    }
    rest.starts_with(['/', '?', '#']).then_some(rest)
}

fn path_only(path: &str) -> &str {
    path.split(['?', '#']).next().unwrap_or(path)
}

pub fn classify(href: &str, origin: &str) -> LinkTarget {
    if let Some(path) = same_origin_path(href, origin) {
        let pathname = path_only(path);
        if let Some(rest) = pathname.strip_prefix("/files/")
            && let Some((token, name)) = rest.split_once('/')
            && token.len() == 32
            && token.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
            && !name.is_empty()
            && !name.contains('/')
            && let Some(decoded) = percent_decode(name)
        {
            return LinkTarget::File { token: token.to_string(), name: decoded, href: pathname.to_string() };
        }
        if let Some(rest) = pathname.strip_prefix("/sandboxes/") {
            let parts: Vec<&str> = rest.trim_end_matches('/').split('/').collect();
            if parts.len() == 3
                && parts[1] == "sessions"
                && !parts[0].is_empty()
                && !parts[2].is_empty()
                && let (Some(sandbox), Some(session_id)) = (percent_decode(parts[0]), percent_decode(parts[2]))
            {
                return LinkTarget::Session { sandbox, session_id };
            }
        }
        return LinkTarget::Site(path.to_string());
    }
    if let Some(local) = local_port(href) {
        return local;
    }
    LinkTarget::External(href.to_string())
}

fn local_port(href: &str) -> Option<LinkTarget> {
    let rest = href.strip_prefix("http://").or_else(|| href.strip_prefix("https://"))?;
    let split = rest.find(['/', '?', '#']).unwrap_or(rest.len());
    let (authority, tail) = rest.split_at(split);
    let (host, port) = authority.rsplit_once(':')?;
    if !["localhost", "127.0.0.1", "0.0.0.0", "[::1]", "[::]"].contains(&host) {
        return None;
    }
    let port: u16 = port.parse().ok().filter(|p| *p > 0)?;
    let path = if tail.is_empty() { "/".to_string() } else if tail.starts_with('/') { tail.to_string() } else { format!("/{tail}") };
    Some(LinkTarget::LocalPort { port, path })
}

pub fn with_link_cards(blocks: Vec<Block>, origin: &str) -> Vec<Block> {
    let mut out = Vec::with_capacity(blocks.len());
    for block in blocks {
        let Block::Text { kind, text, spans, links } = &block else {
            out.push(block);
            continue;
        };
        let cards: Vec<(Range<usize>, Block)> = links
            .iter()
            .filter_map(|(range, href)| match classify(href, origin) {
                LinkTarget::File { token, name, href } => Some((range.clone(), Block::FileCard { token, name: name.into(), href })),
                LinkTarget::Session { sandbox, session_id } => {
                    let label = &text[range.clone()];
                    let bare = label == href.as_str() || label.trim_start_matches("https://").trim_start_matches("http://").contains("/sessions/");
                    Some((range.clone(), Block::Session { sandbox, session_id, label: (!bare).then(|| SharedString::from(label.to_string())) }))
                }
                _ => None,
            })
            .collect();
        if cards.is_empty() {
            out.push(block);
            continue;
        }
        let mut leftover = text.to_string();
        for (range, _) in cards.iter().rev() {
            leftover.replace_range(range.clone(), "");
        }
        let only_links = *kind == TextKind::Paragraph && leftover.trim().chars().all(|c| c.is_whitespace() || matches!(c, ',' | '·' | '-' | ':'));
        if only_links {
            out.extend(cards.into_iter().map(|(_, card)| card));
            continue;
        }
        let files: Vec<Block> = cards.into_iter().filter(|(_, card)| matches!(card, Block::FileCard { .. })).map(|(_, card)| card).collect();
        out.push(Block::Text { kind: kind.clone(), text: text.clone(), spans: spans.clone(), links: links.clone() });
        out.extend(files);
    }
    out
}

pub fn heading_size(level: u8) -> f32 {
    if level <= 2 { 15. } else { 14.5 }
}

#[cfg(test)]
mod tests {
    use super::*;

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

    #[test]
    fn tables_and_bare_links() {
        let blocks = parse("| a | b |\n|---|--:|\n| **x** | 2 |\n\nSee https://example.com/p?_ent=abc&x=1.");
        match &blocks[0] {
            Block::Table { header, rows, align, .. } => {
                assert_eq!(header[1].text.as_ref(), "b");
                assert_eq!(rows[0][0].text.as_ref(), "x");
                assert_eq!(align[1], Align::Right);
            }
            other => panic!("unexpected {other:?}"),
        }
        match &blocks[1] {
            Block::Text { text, links, .. } => {
                assert_eq!(text.as_ref(), "See https://example.com/p?x=1.");
                assert_eq!(links[0].1, "https://example.com/p?_ent=abc&x=1");
            }
            other => panic!("unexpected {other:?}"),
        }
    }

    #[test]
    fn classifies_links() {
        let origin = "https://ent.example";
        let token = "0123456789abcdef0123456789abcdef";
        assert_eq!(
            classify(&format!("{origin}/files/{token}/a%20b.png"), origin),
            LinkTarget::File { token: token.into(), name: "a b.png".into(), href: format!("/files/{token}/a%20b.png") }
        );
        assert_eq!(classify("/sandboxes/box/sessions/abc", origin), LinkTarget::Session { sandbox: "box".into(), session_id: "abc".into() });
        assert_eq!(classify("http://localhost:3000/x?y=1", origin), LinkTarget::LocalPort { port: 3000, path: "/x?y=1".into() });
        assert_eq!(classify("https://other.example/files/x", origin), LinkTarget::External("https://other.example/files/x".into()));
        let blocks = with_link_cards(parse(&format!("{origin}/files/{token}/report.pdf")), origin);
        assert!(matches!(&blocks[0], Block::FileCard { .. }));
    }
}
