//! One query at one change, for one reader.

use std::collections::{HashMap, HashSet};
use std::ops::{ControlFlow, Range};
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Instant;

use anyhow::{Result, ensure};
use find_index::Place;
use find_source::Hash;
use find_symbols::Parser;
use grep_regex::RegexMatcher;
use grep_searcher::Searcher;

use crate::check::{self, Paths};
use crate::definitions;
use crate::read::{self, Bounds};
use crate::tree::Tree;
use crate::{Answer, Contents, Cut, Def, Engine, Error, File, Limits, Line, Query, Scope, Target, index_error, pool};

/// A content over this is matched in pieces, so that `stop` is seen within it.
const PIECE: usize = 1 << 20;
/// A definition is shown up to here.
const DEF_LINES: usize = 200;
const DEF_BYTES: usize = 16 << 10;

/// What one content has for the query.
#[derive(Clone, Default)]
struct Found {
    lines: Vec<Line>,
    /// Numbers of the matching ones: a match of nothing marks no span.
    matched: Vec<u32>,
    defs: Vec<Def>,
    more: bool,
}

impl Found {
    fn is_empty(&self) -> bool {
        self.lines.is_empty() && self.defs.is_empty()
    }

    /// Memory of its text.
    fn bytes(&self) -> usize {
        self.lines.iter().map(|l| l.text.len() + 64).sum::<usize>()
            + self.defs.iter().map(|d| d.text.len() + 96).sum::<usize>()
    }
}

/// What a thread needs to check one content.
struct Checker<'a> {
    query: &'a Query,
    matcher: &'a RegexMatcher,
    limits: Limits,
    stopped: &'a AtomicBool,
}

impl Checker<'_> {
    /// The matching lines, only within `ranges` if the index gave any. `None` if stopped.
    fn text(&self, searcher: &mut Searcher, data: &[u8], ranges: Option<&[Range<u64>]>) -> Result<Option<Found>> {
        let whole = [0..data.len() as u64];
        // One past the cap shows that there is more.
        let cap = self.limits.per_file + 1;
        let split = !check::needs_whole(self.query);
        let mut lines = Vec::new();
        let (mut counted, mut before) = (0, 0);
        for range in ranges.unwrap_or(&whole) {
            let (mut from, end) = (range.start as usize, (range.end as usize).min(data.len()));
            while from < end && lines.len() < cap {
                if self.stopped.load(Ordering::Relaxed) {
                    return Ok(None);
                }
                // Pieces end at line ends.
                let to = match data.get(from + PIECE..end) {
                    Some(rest) if split => {
                        rest.iter().position(|&b| b == b'\n').map_or(end, |p| from + PIECE + p + 1)
                    }
                    _ => end,
                };
                before += data[counted..from].iter().filter(|&&b| b == b'\n').count();
                counted = from;
                check::lines(searcher, self.matcher, &data[from..to], u32::try_from(before)?, cap, &mut lines)?;
                from = to;
            }
        }
        let more = lines.len() > self.limits.per_file;
        lines.truncate(self.limits.per_file);
        let matched: Vec<u32> = lines.iter().map(|l| l.n).collect();
        let lines = check::with_context(data, lines, self.limits.context);
        Ok(Some(Found {
            lines,
            matched,
            defs: Vec::new(),
            more,
        }))
    }

    /// The definitions whose name is the one asked, or starts with it. Without `places` the content is parsed.
    fn definitions(
        &self,
        searcher: &mut Searcher,
        parser: &mut Parser,
        path: &str,
        data: &[u8],
        places: Option<&[Place]>,
    ) -> Result<Found> {
        let mut found = Found::default();
        if !check::has_match(searcher, self.matcher, data)? {
            return Ok(found);
        }
        let first = data.split(|&b| b == b'\n').next().unwrap_or_default();
        let Some(lang) = find_symbols::Lang::of(path, first) else {
            return Ok(found);
        };
        let fold = |s: &str| if self.query.case { s.to_string() } else { s.to_lowercase() };
        let wanted = fold(&self.query.pattern);
        let mut defs = match places {
            Some(places) => definitions::stored(data, places)?,
            None => definitions::parse(parser, lang, data),
        };
        defs.retain(|d| {
            let name = fold(&d.name);
            if self.query.word { name == wanted } else { name.starts_with(&wanted) }
        });
        found.more = defs.len() > self.limits.per_file;
        defs.truncate(self.limits.per_file);
        let lines: Vec<&[u8]> = data.split(|&b| b == b'\n').collect();
        for d in defs {
            let body = lines.get(d.start_line as usize - 1..(d.end_line as usize).min(lines.len()));
            let mut text = String::new();
            let mut clipped = false;
            for (i, line) in body.unwrap_or_default().iter().enumerate() {
                let line = String::from_utf8_lossy(line);
                if i == DEF_LINES || text.len() + line.len() + 1 > DEF_BYTES {
                    clipped = true;
                    break;
                }
                text.push_str(&line);
                text.push('\n');
            }
            found.defs.push(Def {
                name: d.name,
                kind: d.kind,
                start: d.start_line,
                end: d.end_line,
                text,
                clipped,
            });
        }
        Ok(found)
    }
}

/// Bytes a string takes in JSON.
fn json(s: &str) -> usize {
    s.bytes()
        .map(|b| match b {
            b'"' | b'\\' | b'\n' | b'\r' | b'\t' => 2,
            0..0x20 => 6,
            _ => 1,
        })
        .sum()
}

fn line_cost(l: &Line) -> usize {
    json(&l.text) + 40 + l.spans.len() * 12
}

fn def_cost(d: &Def) -> usize {
    json(&d.name) + json(&d.text) + 80
}

/// How much of an answer is used.
struct Room {
    limits: Limits,
    lines: usize,
    bytes: usize,
}

impl Room {
    fn take(&mut self, cost: usize) -> Option<Cut> {
        if self.lines == self.limits.max_lines {
            return Some(Cut::Lines);
        }
        if self.bytes + cost > self.limits.max_bytes {
            return Some(Cut::Bytes);
        }
        (self.lines, self.bytes) = (self.lines + 1, self.bytes + cost);
        None
    }

    /// What of `found` still fits, and why the rest does not. Context goes with its match.
    fn fit(&mut self, found: Found) -> (Vec<Line>, Vec<Def>, Option<Cut>) {
        let mut defs = Vec::new();
        for def in found.defs {
            if let Some(cut) = self.take(def_cost(&def)) {
                return (Vec::new(), defs, Some(cut));
            }
            defs.push(def);
        }
        let context = self.limits.context;
        let all = found.lines;
        let mut taken = vec![false; all.len()];
        let mut cut = None;
        let matched = |j: usize| found.matched.binary_search(&all[j].n).is_ok();
        for i in (0..all.len()).filter(|&i| matched(i)) {
            let near = |j: usize| all[j].n.abs_diff(all[i].n) <= context;
            let from = (0..i).rev().take_while(|&j| near(j)).last().unwrap_or(i);
            let to = (i + 1..all.len()).take_while(|&j| near(j)).last().unwrap_or(i);
            let group: Vec<usize> = (from..=to)
                .filter(|&j| !taken[j] && (j == i || !matched(j)))
                .collect();
            cut = self.take(group.iter().map(|&j| line_cost(&all[j])).sum());
            if cut.is_some() {
                break;
            }
            group.iter().for_each(|&j| taken[j] = true);
        }
        let lines = all.into_iter().zip(taken).filter_map(|(l, t)| t.then_some(l)).collect();
        (lines, defs, cut)
    }
}

/// The part of a path after the last `/`, from its last dot: what tells its language.
fn suffix(path: &str) -> &str {
    let name = path.rsplit('/').next().unwrap_or(path);
    name.rfind('.').map_or(name, |dot| &name[dot..])
}

impl<S: Contents> Engine<S> {
    /// The answer for a reader who does not see what `scope` hides. `stop` is asked while working.
    pub fn search(&self, query: &Query, limits: &Limits, scope: &Scope, stop: &dyn Fn() -> bool) -> Result<Answer> {
        let start = Instant::now();
        let limits = limits.clamped();
        let tip = self.source.tip();
        let at = query.at.unwrap_or(tip);
        ensure!(at <= tip, Error::At);
        ensure!(!query.pattern.is_empty(), Error::Pattern);
        let matcher = check::matcher(query)?;
        let filter = Paths::new(query)?;
        let plan = check::plan(query)?;

        let stopped = AtomicBool::new(false);
        let mut tick = || {
            if !stopped.load(Ordering::Relaxed) && (stop() || start.elapsed() >= limits.deadline) {
                stopped.store(true, Ordering::Relaxed);
            }
        };
        let mut answer = Answer {
            at,
            ..Answer::default()
        };
        let tree = self.tree(at)?;
        tick();

        // Skipping a posting that is not worth reading depends on every content of the index, hidden
        // ones too, and would show in what gets read and where an answer is cut.
        let skip = scope.hides.is_none().then_some(find_index::SKIP);

        // The candidates, as positions in the tree: every file when the index cannot help. Of a
        // big content, only the chunks the index points to are matched.
        let mut ranged: HashMap<Hash, Vec<Range<u64>>> = HashMap::new();
        let mut candidates = match self.index.matching_iter(&plan, None, false, skip).map_err(index_error)? {
            None => tree.all.clone(),
            Some(hits) => {
                let chunks = query.kind == Target::Text && !check::needs_whole(query);
                let mut files = tree.unindexed.clone();
                for (i, hit) in hits.enumerate() {
                    if i % 256 == 0 {
                        tick();
                    }
                    if stopped.load(Ordering::Relaxed) {
                        break;
                    }
                    let hit = hit.map_err(index_error)?;
                    let of_doc = tree.files_of_doc(hit.doc);
                    if of_doc.is_empty() {
                        continue;
                    }
                    files.extend_from_slice(of_doc);
                    if chunks && !hit.ranges.is_empty() {
                        ranged.insert(self.index.hash(hit.doc).map_err(index_error)?, hit.ranges);
                    }
                }
                files.sort_unstable();
                files.dedup();
                files
            }
        };
        if stopped.load(Ordering::Relaxed) {
            (answer.cut, answer.next) = (Some(Cut::Time), query.after.clone());
            return Ok(answer);
        }
        // PERMISSIONS: nothing below may see a hidden path.
        candidates.retain(|&f| scope.hides.is_none_or(|hides| !hides(tree.path(f as usize))));
        candidates.retain(|&f| filter.allows(tree.path(f as usize)));
        if let Some(after) = &query.after {
            candidates.retain(|&f| tree.path(f as usize).split('/').gt(after.split('/')));
        }

        // Where the index is sure there is no definition of the name, the file is not read.
        let without = self.without_definition(query, at, &tree, &candidates, skip)?;

        // Contents at several of the candidates are checked once: the first and the last of each.
        let mut shared: HashMap<Hash, (usize, usize)> = HashMap::new();
        if query.kind == Target::Text {
            for (i, &f) in candidates.iter().enumerate() {
                if tree.shared[f as usize] {
                    shared.entry(tree.hashes[f as usize]).and_modify(|s| s.1 = i).or_insert((i, i));
                }
            }
        }
        let repeated = |i: usize| {
            let f = candidates[i] as usize;
            shared.get(&tree.hashes[f]).is_some_and(|s| s.0 != i)
        };

        // The read budget is applied up front, so the answer does not depend on timing. The first
        // candidate always goes, so that a client can always go on.
        let mut planned = 0u64;
        let readable = (0..candidates.len())
            .take_while(|&i| {
                if !repeated(i) && !without.contains(&candidates[i]) {
                    planned = planned.saturating_add(tree.sizes[candidates[i] as usize]);
                }
                i == 0 || planned <= limits.max_read_bytes
            })
            .count();

        let bounds = Bounds::new(limits.threads);
        let checker = Checker {
            query,
            matcher: &matcher,
            limits,
            stopped: &stopped,
        };
        let check_one = |state: &mut (read::Scratch, Vec<u8>, Searcher, Parser), i: usize| -> Result<Option<Found>> {
            let (scratch, data, searcher, parser) = state;
            let f = candidates[i] as usize;
            let hash = &tree.hashes[f];
            if without.contains(&candidates[i]) {
                return Ok(Some(Found::default()));
            }
            let places = match query.kind {
                Target::Definitions => self.places(&tree, f)?,
                Target::Text => None,
            };
            if places.as_ref().is_some_and(Vec::is_empty) {
                return Ok(Some(Found::default()));
            }
            self.source.read_reusing(hash, data, scratch).map_err(|_| Error::Source)?;
            // A content with a NUL is binary: never searched, indexed or not.
            let found = if data.contains(&0) {
                Some(Found::default())
            } else if query.kind == Target::Definitions {
                Some(checker.definitions(searcher, parser, tree.path(f), data, places.as_deref())?)
            } else {
                checker.text(searcher, data, ranged.get(hash).map(Vec::as_slice))?
            };
            read::shrink(data);
            Ok(found)
        };
        let state = || (bounds.scratch(), Vec::new(), check::searcher(), Parser::new());

        // Results of shared contents: some are kept, the others are checked again.
        let mut kept: HashMap<Hash, Option<Found>> = HashMap::new();
        let mut kept_bytes = 0;
        let mut again = state();
        let mut room = Room {
            limits,
            lines: 0,
            bytes: 128,
        };
        // The last path that is wholly answered for.
        let mut done: Option<usize> = None;
        pool::ordered(
            limits.threads,
            readable,
            pool::Weights {
                cap: bounds.flying,
                of: &|i| if repeated(i) { 0 } else { tree.sizes[candidates[i] as usize] },
                // Once checked, only the results stay.
                held: &|r: &Result<Option<Option<Found>>>| match r {
                    Ok(Some(Some(found))) => found.bytes() as u64,
                    _ => 0,
                },
            },
            state,
            // `None`: stopped. `Some(None)`: an earlier path had the same content. An error is
            // only the answer's if the answer gets that far.
            |state, i| {
                Ok(if stopped.load(Ordering::Relaxed) {
                    Ok(None)
                } else if repeated(i) {
                    Ok(Some(None))
                } else {
                    check_one(state, i).map(|found| found.map(Some))
                })
            },
            &mut tick,
            |i, result| {
                let Some(result) = result? else {
                    answer.cut = Some(Cut::Time);
                    return Ok(ControlFlow::Break(()));
                };
                let f = candidates[i] as usize;
                let hash = tree.hashes[f];
                let found = match result {
                    Some(found) => Some(found),
                    None => match kept.get(&hash) {
                        Some(Some(found)) => Some(found.clone()),
                        // It had results and there was no room to keep them.
                        Some(None) => check_one(&mut again, i)?,
                        None => Some(Found::default()),
                    },
                };
                let Some(found) = found else {
                    answer.cut = Some(Cut::Time);
                    return Ok(ControlFlow::Break(()));
                };
                if let Some(&(first, last)) = shared.get(&hash) {
                    if first == i && last > i && !found.is_empty() {
                        let size = found.bytes();
                        let fits = kept_bytes + size <= bounds.kept;
                        kept_bytes += if fits { size } else { 0 };
                        kept.insert(hash, fits.then(|| found.clone()));
                    } else if last == i
                        && let Some(Some(old)) = kept.remove(&hash)
                    {
                        kept_bytes -= old.bytes();
                    }
                }
                if !found.is_empty() {
                    if answer.files.len() == limits.max_files {
                        answer.cut = Some(Cut::Files);
                        return Ok(ControlFlow::Break(()));
                    }
                    let path = tree.path(f);
                    let header = json(path) + 64;
                    room.bytes += header;
                    let more = found.more;
                    let (lines, defs, cut) = room.fit(found);
                    if lines.is_empty() && defs.is_empty() {
                        answer.cut = cut;
                        return Ok(ControlFlow::Break(()));
                    }
                    answer.files.push(File {
                        path: path.to_string(),
                        tx: self.last_change(&tree, f, at)?,
                        lines,
                        defs,
                        more: more || cut.is_some(),
                    });
                    if cut.is_some() {
                        (answer.cut, done) = (cut, Some(i));
                        return Ok(ControlFlow::Break(()));
                    }
                }
                done = Some(i);
                Ok(ControlFlow::Continue(()))
            },
        )?;
        if answer.cut.is_none() && readable < candidates.len() {
            answer.cut = Some(Cut::Read);
        }
        if answer.cut.is_some() {
            answer.next = done
                .map(|i| tree.path(candidates[i] as usize).to_string())
                .or_else(|| query.after.clone());
        }
        Ok(answer)
    }

    /// Whether what the index took from a content holds at `path`: it was analysed at one of the paths
    /// the content had, so all of them must be of the same language as this one.
    fn same_language(&self, doc: u32, path: &str) -> Result<bool> {
        let here = suffix(path);
        let lives = self.index.lives(doc).map_err(index_error)?;
        Ok(lives.iter().all(|l| suffix(&l.path) == here))
    }

    /// Where the definitions of a file are, if the index can tell.
    fn places(&self, tree: &Tree, file: usize) -> Result<Option<Vec<Place>>> {
        let Some(doc) = tree.doc(file) else { return Ok(None) };
        let Some(places) = self.index.places(doc).map_err(index_error)? else {
            return Ok(None);
        };
        Ok(self.same_language(doc, tree.path(file))?.then_some(places))
    }

    /// The candidates that need not be read: the index has definitions for their content and none has
    /// the name. Only for exact names. The index ignores case as the comparison does, but for a
    /// capital dotted I, whose lower case is two characters.
    fn without_definition(
        &self,
        query: &Query,
        at: u32,
        tree: &Tree,
        candidates: &[u32],
        skip: Option<u64>,
    ) -> Result<HashSet<u32>> {
        let mut out = HashSet::new();
        let dotted = !query.case && query.pattern.to_lowercase().contains('\u{307}');
        if query.kind != Target::Definitions || !query.word || dotted {
            return Ok(out);
        }
        let found = self
            .index
            .definition_candidates(query.pattern.as_bytes(), Some(at.min(self.index.tip())), skip)
            .map_err(index_error)?;
        let may: HashSet<u32> = found.defining.into_iter().chain(found.unchecked).collect();
        for &f in candidates {
            if let Some(doc) = tree.doc(f as usize)
                && !tree.fresh.contains_key(&f)
                && !may.contains(&doc)
                && self.same_language(doc, tree.path(f as usize))?
            {
                out.insert(f);
            }
        }
        Ok(out)
    }

    fn last_change(&self, tree: &Tree, file: usize, at: u32) -> Result<u32> {
        if let Some(&change) = tree.fresh.get(&(file as u32)) {
            return Ok(change);
        }
        let doc = tree.doc(file).ok_or(Error::Damaged)?;
        let change = self
            .index
            .last_change(doc, tree.path(file), at.min(self.index.tip()))
            .map_err(index_error)?;
        Ok(change.ok_or(Error::Damaged)?)
    }
}
