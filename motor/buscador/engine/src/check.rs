//! What a query asks of a path and of a line, configured the way `rg` configures itself.

use std::io;

use anyhow::Result;
use find_grams::Plan;
use globset::{GlobBuilder, GlobSet, GlobSetBuilder};
use grep_matcher::Matcher;
use grep_regex::{RegexMatcher, RegexMatcherBuilder};
use grep_searcher::{BinaryDetection, Searcher, SearcherBuilder, Sink, SinkMatch};

use crate::{Error, Line, Query, Target};

/// Longest text of a line in an answer.
const LINE_BYTES: usize = 1000;
/// Of those, how many come before the match of a clipped line.
const BEFORE_MATCH: usize = 200;
/// Matches marked within one line.
const SPANS: usize = 100;

/// A regex only for a text query that asks for one.
fn fixed(query: &Query) -> bool {
    !query.regex || query.kind == Target::Definitions
}

/// The checker: exactly ripgrep's line semantics.
pub(crate) fn matcher(query: &Query) -> Result<RegexMatcher> {
    RegexMatcherBuilder::new()
        .multi_line(true)
        .unicode(true)
        .octal(false)
        .fixed_strings(fixed(query))
        .case_insensitive(!query.case)
        // A definition's name may only start with what was asked.
        .word(query.word && query.kind == Target::Text)
        .line_terminator(Some(b'\n'))
        .dot_matches_new_line(false)
        .build(&query.pattern)
        .map_err(|_| Error::Pattern.into())
}

/// What the index can require, from the same parse as the checker's.
/// Word boundaries consume nothing, so `word` adds no requirement.
pub(crate) fn plan(query: &Query) -> Result<Plan> {
    let pattern = if fixed(query) {
        regex_syntax::escape(&query.pattern)
    } else {
        query.pattern.clone()
    };
    let hir = regex_syntax::ParserBuilder::new()
        .utf8(false)
        .multi_line(true)
        .unicode(true)
        .case_insensitive(!query.case)
        .octal(false)
        .dot_matches_new_line(false)
        .build()
        .parse(&pattern)
        .map_err(|_| Error::Pattern)?;
    Ok(find_grams::plan(&hir))
}

/// Whether the pattern may tell the start of a file from the start of a line, so that only whole
/// files can be checked.
pub(crate) fn needs_whole(query: &Query) -> bool {
    !fixed(query) && ["\\A", "\\z", "(?"].iter().any(|s| query.pattern.contains(s))
}

pub(crate) fn searcher() -> Searcher {
    SearcherBuilder::new()
        .line_number(true)
        .binary_detection(BinaryDetection::none())
        .bom_sniffing(false)
        .build()
}

/// The text of a line, a window around its first match if it is long, with the matches marked.
pub(crate) fn render(n: u32, line: &[u8], matches: &[(usize, usize)]) -> Line {
    let boundary = |i: usize| i >= line.len() || (line[i] & 0xC0) != 0x80;
    let (mut from, mut to) = (0, line.len());
    if line.len() > LINE_BYTES {
        let first = matches.first().map_or(0, |m| m.0);
        from = first.saturating_sub(BEFORE_MATCH).min(line.len() - LINE_BYTES);
        to = from + LINE_BYTES;
        // Never more than three steps in valid UTF-8; bytes that are not stay where they are.
        for _ in 0..3 {
            from += usize::from(!boundary(from));
            to -= usize::from(!boundary(to));
        }
    }
    let mut text = String::new();
    let mut spans = Vec::new();
    let mut done = from;
    // Converted piece by piece, so that the offsets hold when bytes that are not UTF-8 grow.
    for &(a, b) in matches {
        let (a, b) = (a.clamp(done, to), b.clamp(done, to));
        if a == b {
            continue;
        }
        text.push_str(&String::from_utf8_lossy(&line[done..a]));
        let start = text.len() as u32;
        text.push_str(&String::from_utf8_lossy(&line[a..b]));
        spans.push((start, text.len() as u32));
        done = b;
    }
    text.push_str(&String::from_utf8_lossy(&line[done..to]));
    Line {
        n,
        text,
        spans,
        clipped: from > 0 || to < line.len(),
    }
}

struct Collect<'a> {
    matcher: &'a RegexMatcher,
    out: &'a mut Vec<Line>,
    /// Lines of the file before the part being searched.
    before: u32,
    cap: usize,
}

impl Sink for Collect<'_> {
    type Error = io::Error;

    fn matched(&mut self, _: &Searcher, m: &SinkMatch<'_>) -> io::Result<bool> {
        let line = m.bytes();
        let line = line.strip_suffix(b"\n").unwrap_or(line);
        let mut matches = Vec::new();
        self.matcher
            .find_iter(line, |found| {
                matches.push((found.start(), found.end()));
                matches.len() < SPANS
            })
            .map_err(|_| io::Error::other("match"))?;
        let number = u32::try_from(m.line_number().unwrap_or(0)).map_err(io::Error::other)?;
        self.out.push(render(number + self.before, line, &matches));
        Ok(self.out.len() < self.cap)
    }
}

/// Adds the matching lines of `part`, which starts after `before` lines, until `out` has `cap`.
pub(crate) fn lines(
    searcher: &mut Searcher,
    matcher: &RegexMatcher,
    part: &[u8],
    before: u32,
    cap: usize,
    out: &mut Vec<Line>,
) -> Result<()> {
    let sink = Collect {
        matcher,
        out,
        before,
        cap,
    };
    searcher.search_slice(matcher, part, sink).map_err(|_| Error::Source)?;
    Ok(())
}

/// The matches with `context` lines around each, in order.
pub(crate) fn with_context(content: &[u8], matches: Vec<Line>, context: u32) -> Vec<Line> {
    if context == 0 || matches.is_empty() {
        return matches;
    }
    let mut out = Vec::new();
    let mut matches = matches.into_iter().peekable();
    // Matches behind the current line: the last one tells whether it is still near.
    let mut last: Option<u32> = None;
    let body = content.strip_suffix(b"\n").unwrap_or(content);
    for (i, line) in body.split(|&b| b == b'\n').enumerate() {
        let n = i as u32 + 1;
        if let Some(found) = matches.next_if(|m| m.n == n) {
            out.push(found);
            last = Some(n);
        } else if last.is_some_and(|l| n - l <= context)
            || matches.peek().is_some_and(|m| m.n - n <= context)
        {
            out.push(render(n, line, &[]));
        } else if matches.peek().is_none() {
            break;
        }
    }
    out
}

/// Whether any line matches.
pub(crate) fn has_match(searcher: &mut Searcher, matcher: &RegexMatcher, content: &[u8]) -> Result<bool> {
    struct First(bool);
    impl Sink for First {
        type Error = io::Error;
        fn matched(&mut self, _: &Searcher, _: &SinkMatch<'_>) -> io::Result<bool> {
            self.0 = true;
            Ok(false)
        }
    }
    let mut first = First(false);
    searcher.search_slice(matcher, content, &mut first).map_err(|_| Error::Source)?;
    Ok(first.0)
}

/// Which paths a query looks at.
pub(crate) struct Paths {
    include: Option<GlobSet>,
    exclude: GlobSet,
}

fn globs(patterns: &[String]) -> Result<GlobSet> {
    let mut set = GlobSetBuilder::new();
    for p in patterns {
        let p = match p.strip_prefix('/') {
            Some(rooted) => rooted.to_string(),
            None if !p.contains('/') => format!("**/{p}"),
            None => p.clone(),
        };
        set.add(GlobBuilder::new(&p).literal_separator(true).build().map_err(|_| Error::Glob)?);
    }
    Ok(set.build().map_err(|_| Error::Glob)?)
}

impl Paths {
    pub fn new(query: &Query) -> Result<Paths> {
        let include = &query.include;
        Ok(Paths {
            include: (!include.is_empty()).then(|| globs(include)).transpose()?,
            exclude: globs(&query.exclude)?,
        })
    }

    pub fn allows(&self, path: &str) -> bool {
        self.include.as_ref().is_none_or(|g| g.is_match(path)) && !self.exclude.is_match(path)
    }
}
