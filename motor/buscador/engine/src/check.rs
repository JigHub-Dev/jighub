//! What a query asks of a path and of a line, configured the way `rg` configures itself.

use std::borrow::Cow;
use std::collections::HashSet;
use std::io;

use anyhow::Result;
use find_grams::Plan;
use globset::{GlobBuilder, GlobSet, GlobSetBuilder};
use grep_matcher::Matcher;
use grep_regex::{RegexMatcher, RegexMatcherBuilder};
use grep_searcher::{BinaryDetection, Searcher, SearcherBuilder, Sink, SinkMatch};
use regex_syntax::hir::{Class, ClassUnicode, ClassUnicodeRange, Hir, HirKind, Look, Repetition};

use crate::{Error, Line, Query, Target, Total};

/// Longest text of a line in an answer.
const LINE_BYTES: usize = 1000;
/// Of those, how many come before the match of a clipped line.
const BEFORE_MATCH: usize = 200;
/// Matches marked within one line.
const SPANS: usize = 100;
/// Matches counted within one line.
const COUNTED: u32 = 1000;

/// A regex only for a text query that asks for one.
fn fixed(query: &Query) -> bool {
    !query.regex || query.kind == Target::Definitions
}

/// The checker: exactly ripgrep's line semantics.
pub(crate) fn matcher(query: &Query) -> Result<RegexMatcher> {
    // A definition's name may only start with what was asked.
    let word = query.word && query.kind == Target::Text;
    builder(query.case, fixed(query), word)
        .build(&query.pattern)
        .map_err(|_| Error::Pattern.into())
}

fn builder(case: bool, fixed: bool, word: bool) -> RegexMatcherBuilder {
    let mut builder = RegexMatcherBuilder::new();
    builder
        .multi_line(true)
        .unicode(true)
        .octal(false)
        .fixed_strings(fixed)
        .case_insensitive(!case)
        .word(word)
        .line_terminator(Some(b'\n'))
        .dot_matches_new_line(false);
    builder
}

/// A matcher that finds every line the checker would, and maybe more, much faster: the expression without its word
/// boundaries. Across a letter outside ASCII, a Unicode boundary makes the regex engine fall back to its slowest way,
/// for all the text; without them only the lines found are matched like that. The big classes (`\d`, `\w`) take any
/// character beyond ASCII, so that it costs little to make. `None` if there are no boundaries to take out.
pub(crate) fn finder(query: &Query, hir: &Hir) -> Option<RegexMatcher> {
    let bounded = hir.properties().look_set().contains_word_unicode();
    if query.kind != Target::Text || !(query.word || bounded) {
        return None;
    }
    let built = if bounded {
        builder(query.case, false, false).build(&unbounded(hir).to_string())
    } else {
        builder(query.case, fixed(query), false).build(&query.pattern)
    };
    built.ok()
}

/// A class with more ranges than this is slow to build into a matcher.
const BIG_CLASS: usize = 16;

fn unbounded(hir: &Hir) -> Hir {
    let all = |parts: &[Hir]| parts.iter().map(unbounded).collect();
    match hir.kind() {
        HirKind::Look(Look::Start | Look::End | Look::StartLF | Look::EndLF | Look::StartCRLF | Look::EndCRLF) => {
            hir.clone()
        }
        HirKind::Look(_) => Hir::empty(),
        HirKind::Repetition(r) => Hir::repetition(Repetition {
            sub: Box::new(unbounded(&r.sub)),
            ..r.clone()
        }),
        HirKind::Capture(c) => unbounded(&c.sub),
        HirKind::Concat(parts) => Hir::concat(all(parts)),
        HirKind::Alternation(parts) => Hir::alternation(all(parts)),
        HirKind::Class(Class::Unicode(class)) if class.ranges().len() > BIG_CLASS => {
            let ascii = class.ranges().iter().filter(|r| r.start().is_ascii());
            let ascii = ascii.map(|r| ClassUnicodeRange::new(r.start(), r.end().min('\x7f')));
            let beyond = ClassUnicodeRange::new('\u{80}', char::MAX);
            Hir::class(Class::Unicode(ClassUnicode::new(ascii.chain([beyond]))))
        }
        HirKind::Empty | HirKind::Literal(_) | HirKind::Class(_) => hir.clone(),
    }
}

fn parse(pattern: &str, case: bool) -> Result<Hir> {
    let hir = regex_syntax::ParserBuilder::new()
        .utf8(false)
        .multi_line(true)
        .unicode(true)
        .case_insensitive(!case)
        .octal(false)
        .dot_matches_new_line(false)
        .build()
        .parse(pattern)
        .map_err(|_| Error::Pattern)?;
    Ok(hir)
}

/// The expression as the checker reads it: what the index can require and `needs_whole` come from it.
/// Word boundaries consume nothing, so `word` adds no requirement.
pub(crate) fn hir(query: &Query) -> Result<Hir> {
    if fixed(query) {
        parse(&regex_syntax::escape(&query.pattern), query.case)
    } else {
        parse(&query.pattern, query.case)
    }
}

/// Whether the expression tells the start or end of a file from those of a line, so that only whole
/// files can be checked.
pub(crate) fn needs_whole(hir: &Hir) -> bool {
    let looks = hir.properties().look_set();
    looks.contains(Look::Start) || looks.contains(Look::End)
}

/// What the index can require of a file for `all`, each plan on its own: within one plan everything
/// has to be in the same chunk, and these may be anywhere in the file.
pub(crate) fn required(query: &Query) -> Result<Vec<Plan>> {
    let pieces = query.all.iter().flat_map(|t| t.split(['\n', '\r'])).filter(|t| !t.is_empty());
    pieces
        .map(|t| Ok(find_grams::plan(&parse(&regex_syntax::escape(t), false)?)))
        .collect()
}

/// The texts a whole content must have and must not.
pub(crate) struct Contains {
    all: Vec<RegexMatcher>,
    none: Vec<RegexMatcher>,
}

impl Contains {
    pub fn new(query: &Query) -> Result<Contains> {
        let matchers = |texts: &[String]| {
            let one = |t: &String| {
                RegexMatcherBuilder::new()
                    .unicode(true)
                    .fixed_strings(true)
                    .case_insensitive(true)
                    .build(t)
                    .map_err(|_| Error::Pattern)
            };
            texts.iter().map(one).collect::<Result<Vec<_>, _>>()
        };
        Ok(Contains {
            all: matchers(&query.all)?,
            none: matchers(&query.none)?,
        })
    }

    pub fn has_all(&self, content: &[u8]) -> Result<bool> {
        for m in &self.all {
            if !m.is_match(content).map_err(|_| Error::Source)? {
                return Ok(false);
            }
        }
        Ok(true)
    }

    pub fn has_none(&self, content: &[u8]) -> Result<bool> {
        for m in &self.none {
            if m.is_match(content).map_err(|_| Error::Source)? {
                return Ok(false);
            }
        }
        Ok(true)
    }
}

/// `\r\n` and a lone `\r` as `\n`, as the file is shown. `None` if there is no `\r`.
pub(crate) fn newlines(content: &[u8]) -> Option<Cow<'_, [u8]>> {
    if !content.contains(&b'\r') {
        return None;
    }
    let mut out = Vec::with_capacity(content.len());
    let mut rest = content;
    while let Some(at) = rest.iter().position(|&b| b == b'\r') {
        out.extend_from_slice(&rest[..at]);
        out.push(b'\n');
        rest = &rest[at + 1..];
        rest = rest.strip_prefix(b"\n").unwrap_or(rest);
    }
    out.extend_from_slice(rest);
    Some(Cow::Owned(out))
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
        matches: 0,
        clipped: from > 0 || to < line.len(),
    }
}

/// Where the matching lines go: the first `cap` are kept, and with `total` all of them are counted.
pub(crate) struct Out<'a> {
    pub lines: &'a mut Vec<Line>,
    pub cap: usize,
    pub total: Option<&'a mut Total>,
}

struct Collect<'a, 'b> {
    matcher: &'a RegexMatcher,
    out: &'a mut Out<'b>,
    /// Lines of the file before the part being searched.
    before: u32,
}

impl Sink for Collect<'_, '_> {
    type Error = io::Error;

    fn matched(&mut self, _: &Searcher, m: &SinkMatch<'_>) -> io::Result<bool> {
        let line = m.bytes();
        let line = line.strip_suffix(b"\n").unwrap_or(line);
        let keep = self.out.lines.len() < self.out.cap;
        let mut matches = Vec::new();
        let mut count = 0;
        self.matcher
            .find_iter(line, |found| {
                if !found.is_empty() {
                    count += 1;
                    if keep && matches.len() < SPANS {
                        matches.push((found.start(), found.end()));
                    }
                }
                count < COUNTED
            })
            .map_err(|_| io::Error::other("match"))?;
        // A line with only empty matches is no result.
        if count == 0 {
            return Ok(true);
        }
        if let Some(total) = self.out.total.as_deref_mut() {
            total.lines += 1;
            total.matches += u64::from(count);
        }
        if keep {
            let number = u32::try_from(m.line_number().unwrap_or(0)).map_err(io::Error::other)?;
            let mut shown = render(number + self.before, line, &matches);
            shown.matches = count;
            self.out.lines.push(shown);
        }
        Ok(self.out.total.is_some() || self.out.lines.len() < self.out.cap)
    }
}

/// Takes the matching lines of `part`, which starts after `before` lines. `finder` gives the lines `matcher` is
/// asked about.
pub(crate) fn lines(
    searcher: &mut Searcher,
    (finder, matcher): (&RegexMatcher, &RegexMatcher),
    part: &[u8],
    before: u32,
    out: &mut Out<'_>,
) -> Result<()> {
    let sink = Collect { matcher, out, before };
    searcher.search_slice(finder, part, sink).map_err(|_| Error::Source)?;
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
pub(crate) struct Paths<'a> {
    only: Option<HashSet<&'a str>>,
    include: Option<GlobSet>,
    exclude: Option<GlobSet>,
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

impl<'a> Paths<'a> {
    pub fn new(query: &'a Query) -> Result<Paths<'a>> {
        let include = &query.include;
        let paths = &query.paths;
        Ok(Paths {
            only: (!paths.is_empty()).then(|| paths.iter().map(String::as_str).collect()),
            include: (!include.is_empty()).then(|| globs(include)).transpose()?,
            exclude: (!query.exclude.is_empty()).then(|| globs(&query.exclude)).transpose()?,
        })
    }

    pub fn allows_all(&self) -> bool {
        self.only.is_none() && self.include.is_none() && self.exclude.is_none()
    }

    pub fn allows(&self, path: &str) -> bool {
        self.only.as_ref().is_none_or(|set| set.contains(path))
            && self.include.as_ref().is_none_or(|g| g.is_match(path))
            && !self.exclude.as_ref().is_some_and(|g| g.is_match(path))
    }
}
