//! A stack of segments and the questions asked of it.

use std::cmp::Reverse;
use std::collections::BinaryHeap;
use std::collections::binary_heap::PeekMut;
use std::path::Path;

use anyhow::{Result, ensure};
use find_grams::{Gram, Plan, fold, text_grams};

use crate::codec::{Run, push_run};
use crate::definitions::{DEFINITION, Place, decode_places, definition_term};
use crate::segment::{LivesCache, Posting, Segment};
use crate::writer::Doc;

const NO_UNIT: u32 = u32::MAX;

/// `n` documents in a row from `doc`, matched by the units in a row from `unit` (or whole).
#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
struct Stretch {
    doc: u32,
    unit: u32,
    n: u32,
}

/// What `matching_iter` gives.
pub struct Matches<'a> {
    index: &'a Index,
    /// The change documents must have been alive at; `None`: any.
    at: Option<u32>,
    caches: Vec<LivesCache>,
    /// Stretches of each segment, sorted by their first document.
    parts: Vec<Vec<Stretch>>,
    part: usize,
    next: usize,
    /// The stretches that reach the current document: the chunks of a big one come from several.
    open: BinaryHeap<Reverse<Stretch>>,
    units: Vec<u32>,
}

impl Matches<'_> {
    /// The next matched document of the segments, with its units in `self.units`.
    fn step(&mut self) -> Option<(usize, u32)> {
        loop {
            let stretches = self.parts.get(self.part)?;
            let waiting = stretches.get(self.next);
            let doc = match (self.open.peek(), waiting) {
                (Some(Reverse(a)), Some(b)) => a.doc.min(b.doc),
                (Some(Reverse(a)), None) => a.doc,
                (None, Some(b)) => b.doc,
                (None, None) => {
                    (self.part, self.next) = (self.part + 1, 0);
                    continue;
                }
            };
            while let Some(&s) = stretches.get(self.next).filter(|s| s.doc <= doc) {
                self.open.push(Reverse(s));
                self.next += 1;
            }
            self.units.clear();
            while let Some(mut top) = self.open.peek_mut().filter(|s| s.0.doc == doc) {
                let s = &mut top.0;
                if s.unit != NO_UNIT {
                    self.units.push(s.unit);
                }
                if s.n == 1 {
                    PeekMut::pop(top);
                } else {
                    s.doc += 1;
                    s.n -= 1;
                    if s.unit != NO_UNIT {
                        s.unit += 1;
                    }
                }
            }
            return Some((self.part, doc));
        }
    }

    /// `None` for a document that is not to be given.
    fn hit(&mut self, part: usize, doc: u32) -> Result<Option<Hit>> {
        let s = &self.index.segments[part];
        if s.doc(doc - s.base_docs)?.binary {
            return Ok(None);
        }
        if let Some(at) = self.at
            && !self.index.alive(doc, at, &mut self.caches)?
        {
            return Ok(None);
        }
        let mut ranges = Vec::new();
        if !self.units.is_empty()
            && let Some(chunks) = s.chunks_of(doc - s.base_docs)?
        {
            self.units.sort_unstable();
            let mut from = 0;
            for c in chunks {
                if self.units.binary_search(&(s.base_units + c.unit)).is_ok() {
                    ranges.push(u64::from(from)..u64::from(c.end));
                }
                from = c.end;
            }
        }
        Ok(Some(Hit { doc, ranges }))
    }
}

impl Iterator for Matches<'_> {
    type Item = Result<Hit>;

    fn next(&mut self) -> Option<Result<Hit>> {
        loop {
            let (part, doc) = self.step()?;
            if let Some(hit) = self.hit(part, doc).transpose() {
                return Some(hit);
            }
        }
    }
}

/// A choice whose postings add up to this many times the units is held by nearly every one of them: measured on
/// Linux, 4 times covers 70% of the units, 19 times 85% of them and 96% of the bytes, 36 times over 90%.
const CROWDED: u64 = 16;

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Hit {
    pub doc: u32,
    /// The byte ranges of the content that may match: chunks of a big one, empty for the whole of it.
    pub ranges: Vec<std::ops::Range<u64>>,
}

#[derive(Debug, Default, Clone, PartialEq, Eq)]
pub struct DefinitionCandidates {
    /// The extractor found a definition of the name in these (but for a hash collision).
    pub defining: Vec<u32>,
    /// No definitions extracted yet, and the text may have the name.
    pub unchecked: Vec<u32>,
}

/// One stretch during which a content was at a path.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Life {
    pub path: String,
    pub from: u32,
    /// Last change in which it is there, `None` if it still is.
    pub to: Option<u32>,
}

/// A posting (or a whole OR of grams) is not read when checking the candidates it could remove costs less: when
/// their bytes add up to less than this many times the bytes of the posting. Nor is one that holds almost every
/// unit. On Linux a posting byte cost 5 ns and checking a byte 0.8 ns. Passed as `skip`; with `None` every
/// posting is read, and what a query finds does not depend on what else the index holds.
pub const SKIP: u64 = 8;

/// Segments oldest first. Document ids are global: each segment's follow the previous one's.
pub struct Index {
    pub(crate) segments: Vec<Segment>,
}

fn intersect(a: &[Run], b: &[Run]) -> Vec<Run> {
    let (mut i, mut j, mut out) = (0, 0, Vec::new());
    while i < a.len() && j < b.len() {
        let (s, e) = (a[i].0.max(b[j].0), a[i].1.min(b[j].1));
        if s < e {
            out.push((s, e));
        }
        if a[i].1 <= b[j].1 {
            i += 1;
        } else {
            j += 1;
        }
    }
    out
}

fn union(lists: Vec<Vec<Run>>) -> Vec<Run> {
    let mut all: Vec<Run> = lists.into_iter().flatten().collect();
    all.sort_unstable();
    let mut out = Vec::new();
    for r in all {
        push_run(&mut out, r);
    }
    out
}

/// The direct grams of a list, sorted and without repeats, and everything else.
fn split(parts: &[Plan]) -> (Vec<Gram>, Vec<&Plan>) {
    let mut grams = Vec::new();
    let mut others = Vec::new();
    for p in parts {
        match p {
            Plan::Gram(g) => grams.push(*g),
            other => others.push(other),
        }
    }
    grams.sort_unstable();
    grams.dedup();
    (grams, others)
}

/// Ids of any of the postings, marked in a bitmap of the segment, so it costs the same for 2 as for 2,000.
/// With `enough`, gives up (`None`) once that many are marked: the union would hardly remove anything. The biggest
/// postings are read first, so that it shows early.
fn union_postings(seg: &Segment, postings: &mut [(Gram, Posting<'_>)], enough: Option<u64>) -> Result<Option<Vec<Run>>> {
    let mut runs = Vec::new();
    if let [(gram, only)] = &*postings {
        seg.runs(*gram, only, &mut runs)?;
        return Ok(Some(runs));
    }
    let Some(&(first_gram, _)) = postings.first() else { return Ok(Some(runs)) };
    let (base, limit) = seg.ids(first_gram);
    let enough = enough.filter(|&e| postings.iter().map(|p| u64::from(p.1.count())).sum::<u64>() >= e);
    if enough.is_some() {
        postings.sort_by_key(|p| (Reverse(p.1.count()), p.0));
    }
    let mut bits = vec![0u64; ((limit - base) as usize).div_ceil(64)];
    let mut look = 16;
    for (i, (gram, posting)) in postings.iter().enumerate() {
        if let Some(enough) = enough
            && i == look
        {
            if bits.iter().map(|w| u64::from(w.count_ones())).sum::<u64>() >= enough {
                return Ok(None);
            }
            look *= 2;
        }
        runs.clear();
        seg.runs(*gram, posting, &mut runs)?;
        for &(from, to) in &runs {
            let (from, to) = ((from - base) as usize, (to - base) as usize);
            let (first, last) = (from / 64, (to - 1) / 64);
            let head = !0u64 << (from % 64);
            let tail = !0u64 >> (63 - (to - 1) % 64);
            if first == last {
                bits[first] |= head & tail;
            } else {
                bits[first] |= head;
                bits[first + 1..last].fill(!0);
                bits[last] |= tail;
            }
        }
    }
    if enough.is_some_and(|e| bits.iter().map(|w| u64::from(w.count_ones())).sum::<u64>() >= e) {
        return Ok(None);
    }
    runs.clear();
    for (w, &word) in bits.iter().enumerate() {
        let mut left = word;
        while left != 0 {
            let start = left.trailing_zeros();
            let len = (!(left >> start)).trailing_zeros();
            let at = base + w as u32 * 64 + start;
            push_run(&mut runs, (at, at + len));
            left = if start + len == 64 { 0 } else { left & (!0u64 << (start + len)) };
        }
    }
    Ok(Some(runs))
}

/// The documents (global ids) of runs of units.
fn docs_of(seg: &Segment, units: &[Run]) -> Result<Vec<Run>> {
    let mut lists = Vec::new();
    seg.stretches(units, |_, doc, n| lists.push((doc, doc + n)))?;
    Ok(union(vec![lists]))
}

fn defines(plan: &Plan) -> bool {
    match plan {
        Plan::Gram(g) => *g >= DEFINITION,
        Plan::And(p) | Plan::Or(p) => p.iter().any(defines),
        Plan::All | Plan::Nothing => false,
    }
}

fn count(runs: &[Run]) -> u64 {
    runs.iter().map(|&(s, e)| u64::from(e - s)).sum()
}

impl Index {
    pub fn open<P: AsRef<Path>>(paths: &[P]) -> Result<Index> {
        let segments = paths.iter().map(|p| Segment::open(p.as_ref())).collect::<Result<Vec<_>>>()?;
        Index::stack(segments)
    }

    pub(crate) fn stack(segments: Vec<Segment>) -> Result<Index> {
        for pair in segments.windows(2) {
            ensure!(
                pair[1].base_docs == pair[0].base_docs + pair[0].ndocs
                    && pair[1].base_units == pair[0].base_units + pair[0].nunits
                    && pair[1].first_change == pair[0].last_change + 1,
                "segments do not follow each other"
            );
        }
        ensure!(segments.first().is_none_or(|s| s.base_docs == 0 && s.first_change == 1), "no base segment");
        let mut versions = segments.iter().filter_map(Segment::definitions);
        let version = versions.next();
        ensure!(versions.all(|v| Some(v) == version), "segments with definitions of different versions");
        Ok(Index { segments })
    }

    /// Reads and checks every file.
    pub fn verify(&self) -> Result<()> {
        self.segments.iter().try_for_each(Segment::verify)
    }

    pub fn tip(&self) -> u32 {
        self.segments.last().map_or(0, |s| s.last_change)
    }

    /// Version of the extractor of definitions, if any document has them.
    pub fn definitions(&self) -> Option<u32> {
        self.segments.iter().find_map(Segment::definitions)
    }

    /// Documents that still lack definitions.
    pub fn definitions_left(&self) -> Result<u32> {
        let mut left = 0;
        for s in &self.segments {
            left += s.ndocs - count(&s.covered()?) as u32;
        }
        Ok(left)
    }

    /// Where `name` may be defined among what was alive at `at` (`None`: the tip). Never misses a definition:
    /// documents that have none extracted yet come apart, to be checked by the caller.
    pub fn definition_candidates(&self, name: &[u8], at: Option<u32>, skip: Option<u64>) -> Result<DefinitionCandidates> {
        let at = at.unwrap_or_else(|| self.tip());
        let mut folded = Vec::new();
        fold(name, &mut folded);
        let grams = text_grams(&folded).into_iter().map(Plan::Gram).collect::<Vec<_>>();
        let text = if grams.is_empty() { Plan::All } else { Plan::And(grams) };
        let term = Plan::Gram(definition_term(name));
        let mut caches: Vec<LivesCache> = self.segments.iter().map(|_| Default::default()).collect();
        let mut out = DefinitionCandidates::default();
        for s in &self.segments {
            let covered = s.covered()?;
            // What lies between the covered runs.
            let mut missing = Vec::new();
            let mut from = s.base_docs;
            for &(start, end) in covered.iter().chain(&[(s.base_docs + s.ndocs, s.base_docs + s.ndocs)]) {
                if start > from {
                    missing.push((from, start));
                }
                from = end;
            }
            let defining = intersect(&self.eval(s, &term, false, skip)?.unwrap_or_default(), &covered);
            let unchecked = match missing.is_empty() {
                true => missing,
                // A name sits within a line, so within a chunk.
                false => match self.eval(s, &text, true, skip)? {
                    Some(units) => intersect(&docs_of(s, &units)?, &missing),
                    None => missing,
                },
            };
            for (runs, list) in [(defining, &mut out.defining), (unchecked, &mut out.unchecked)] {
                for doc in runs.into_iter().flat_map(|(a, b)| a..b) {
                    if !s.doc(doc - s.base_docs)?.binary && self.alive(doc, at, &mut caches)? {
                        list.push(doc);
                    }
                }
            }
        }
        Ok(out)
    }

    /// The definitions of a document in the order its extractor gave them, `None` if it was not analysed.
    pub fn places(&self, doc: u32) -> Result<Option<Vec<Place>>> {
        let s = &self.segments[self.seg_of(doc)?];
        let local = doc - s.base_docs;
        let size = s.doc(local)?.size;
        s.places(local)?.map(|bytes| decode_places(bytes, size)).transpose()
    }

    /// A plan that asks for definitions must not get "nothing" from an index that has none.
    fn check_plan(&self, plan: &Plan) -> Result<()> {
        if defines(plan) {
            ensure!(self.definitions().is_some(), "this index has no definitions");
            ensure!(self.definitions_left()? == 0, "definitions are not complete: use definition_candidates");
        }
        Ok(())
    }

    pub fn doc_count(&self) -> u32 {
        self.segments.last().map_or(0, |s| s.base_docs + s.ndocs)
    }

    pub(crate) fn seg_of(&self, doc: u32) -> Result<usize> {
        ensure!(doc < self.doc_count(), "no document {doc}");
        Ok(self.segments.partition_point(|s| s.base_docs + s.ndocs <= doc))
    }

    pub(crate) fn doc(&self, doc: u32) -> Result<Doc> {
        let s = &self.segments[self.seg_of(doc)?];
        s.doc(doc - s.base_docs)
    }

    pub fn hash(&self, doc: u32) -> Result<[u8; 32]> {
        Ok(self.doc(doc)?.hash)
    }

    pub fn size(&self, doc: u32) -> Result<u64> {
        Ok(self.doc(doc)?.size)
    }

    pub fn is_binary(&self, doc: u32) -> Result<bool> {
        Ok(self.doc(doc)?.binary)
    }

    /// First document of its lineage.
    pub fn root(&self, doc: u32) -> Result<u32> {
        Ok(self.doc(doc)?.root)
    }

    /// The document with this content.
    pub fn find(&self, hash: &[u8; 32]) -> Result<Option<u32>> {
        for s in &self.segments {
            if let Some(i) = s.find_hash(hash)? {
                return Ok(Some(s.base_docs + i));
            }
        }
        Ok(None)
    }

    /// The change at which this content arrived at `path`, in the life that covers `at`.
    pub fn last_change(&self, doc: u32, path: &str, at: u32) -> Result<Option<u32>> {
        let covers = |l: &Life| l.path == path && l.from <= at && l.to.is_none_or(|to| at <= to);
        Ok(self.lives(doc)?.into_iter().find(covers).map(|l| l.from))
    }

    /// Every life of a document, by start.
    pub fn lives(&self, doc: u32) -> Result<Vec<Life>> {
        let first = self.seg_of(doc)?;
        let mut caches: Vec<LivesCache> = self.segments.iter().map(|_| Default::default()).collect();
        let mut out = Vec::new();
        let mut recs = Vec::new();
        for i in first..self.segments.len() {
            recs.clear();
            self.segments[i].lives_of(doc, &mut caches[i], &mut recs)?;
            for r in &recs {
                let path = self.segments[i].path(r.path)?;
                let to = self.end_of(i, &path, r.to)?;
                out.push(Life { path, from: r.from, to: (to != u32::MAX).then_some(to) });
            }
        }
        out.sort_by(|a, b| (a.from, &a.path).cmp(&(b.from, &b.path)));
        Ok(out)
    }

    /// `to` of a life recorded in segment `i`, with the closes of later ones applied.
    fn end_of(&self, i: usize, path: &str, to: u32) -> Result<u32> {
        if to == u32::MAX {
            for s in &self.segments[i + 1..] {
                if let Some(end) = s.close_of(path)? {
                    return Ok(end);
                }
            }
        }
        Ok(to)
    }

    fn alive(&self, doc: u32, at: u32, caches: &mut [LivesCache]) -> Result<bool> {
        let mut recs = Vec::new();
        for i in self.seg_of(doc)?..self.segments.len() {
            let s = &self.segments[i];
            if s.first_change > at {
                break;
            }
            recs.clear();
            s.lives_of(doc, &mut caches[i], &mut recs)?;
            for r in &recs {
                if r.from > at || r.to < at {
                    continue;
                }
                if r.to != u32::MAX || i + 1 == self.segments.len() {
                    return Ok(true);
                }
                if self.end_of(i, &s.path(r.path)?, r.to)? >= at {
                    return Ok(true);
                }
            }
        }
        Ok(false)
    }

    /// Whether reading a posting of `weight` bytes that holds `count` of the units costs more than checking what
    /// it could remove from `left` (runs of units or of documents; `None`: everything).
    fn not_worth(seg: &Segment, left: Option<&[Run]>, units: bool, weight: u64, count_of: u64, skip: Option<u64>) -> bool {
        let Some(ratio) = skip else { return false };
        let total = u64::from(if units { seg.nunits } else { seg.ndocs }).max(1);
        let bytes = left.map_or(seg.text_bytes, |l| count(l).saturating_mul(seg.text_bytes) / total);
        let n = u64::from(seg.nunits).max(1);
        let removed = u128::from(bytes) * u128::from(n.saturating_sub(count_of)) / u128::from(n);
        u128::from(ratio) * u128::from(weight) > removed
    }

    /// Nine tenths of the units: a filter that keeps more is no filter.
    fn almost_all(seg: &Segment, skip: Option<u64>) -> Option<u64> {
        skip.map(|_| (u64::from(seg.nunits) * 9).div_ceil(10).max(2))
    }

    /// The postings of a plan in one segment, as runs of units if `chunked` and of documents if not. `None` means
    /// everything: nothing worth reading narrows it. Within a `chunked` result, an AND holds inside one chunk.
    fn eval(&self, seg: &Segment, plan: &Plan, chunked: bool, skip: Option<u64>) -> Result<Option<Vec<Run>>> {
        Ok(match plan {
            Plan::All => None,
            Plan::Nothing => Some(Vec::new()),
            Plan::Gram(_) => self.eval(seg, &Plan::And(vec![plan.clone()]), chunked, skip)?,
            Plan::Or(parts) => {
                let (grams, others) = split(parts);
                let mut lists = Vec::new();
                for p in others {
                    match self.eval(seg, p, chunked, skip)? {
                        Some(runs) => lists.push(runs),
                        None => return Ok(None),
                    }
                }
                let found = seg.find_many(&grams)?;
                match self.choice(seg, found, None, chunked, skip)? {
                    Some(runs) => lists.push(runs),
                    None => return Ok(None),
                }
                Some(union(lists))
            }
            Plan::And(parts) => {
                let (grams, others) = split(parts);
                let mut postings = seg.find_many(&grams)?;
                if postings.len() < grams.len() {
                    return Ok(Some(Vec::new()));
                }
                // The rarest first.
                postings.sort_by_key(|(g, p)| (p.weight(), *g));
                let mut acc: Option<Vec<Run>> = None;
                for (gram, posting) in &postings {
                    // Definitions are what the caller asked for, not a filter to drop.
                    let text = *gram < DEFINITION;
                    let held = u64::from(posting.count());
                    if acc.as_ref().is_some_and(Vec::is_empty)
                        || text && Self::almost_all(seg, skip).is_some_and(|most| held >= most)
                        || text && Self::not_worth(seg, acc.as_deref(), chunked, posting.weight(), held, skip)
                    {
                        continue;
                    }
                    let mut runs = Vec::new();
                    seg.runs(*gram, posting, &mut runs)?;
                    if text && !chunked {
                        runs = docs_of(seg, &runs)?;
                    }
                    acc = Some(match acc {
                        None => runs,
                        Some(a) => intersect(&a, &runs),
                    });
                }
                // Then the choices among grams, the cheapest to read first, and last whatever is nested.
                let mut choices: Vec<(u64, &Plan, Vec<(Gram, Posting<'_>)>)> = Vec::new();
                let mut nested = Vec::new();
                for p in others {
                    match p {
                        Plan::Or(o) if o.iter().all(|p| matches!(p, Plan::Gram(_))) => {
                            // A repetition asks for the same choice several times.
                            if choices.iter().all(|c| c.1 != p) {
                                let found = seg.find_many(&split(o).0)?;
                                let weight = found.iter().map(|(_, p)| p.weight()).sum();
                                choices.push((weight, p, found));
                            }
                        }
                        other => nested.push(other),
                    }
                }
                choices.sort_by_key(|c| c.0);
                for (_, _, found) in choices {
                    if acc.as_ref().is_some_and(Vec::is_empty) {
                        break;
                    }
                    if let Some(runs) = self.choice(seg, found, acc.as_deref(), chunked, skip)? {
                        acc = Some(match acc {
                            None => runs,
                            Some(a) => intersect(&a, &runs),
                        });
                    }
                }
                for p in nested {
                    if acc.as_ref().is_some_and(Vec::is_empty) {
                        break;
                    }
                    if let Some(runs) = self.eval(seg, p, chunked, skip)? {
                        acc = Some(match acc {
                            None => runs,
                            Some(a) => intersect(&a, &runs),
                        });
                    }
                }
                acc
            }
        })
    }

    /// Any of these grams: all their postings at once, unless that is not worth it.
    fn choice(
        &self,
        seg: &Segment,
        mut found: Vec<(Gram, Posting<'_>)>,
        left: Option<&[Run]>,
        chunked: bool,
        skip: Option<u64>,
    ) -> Result<Option<Vec<Run>>> {
        let text = found.first().is_some_and(|f| f.0 < DEFINITION);
        if text {
            let weight = found.iter().map(|(_, p)| p.weight()).sum();
            let biggest = found.iter().map(|(_, p)| u64::from(p.count())).max().unwrap_or(0);
            let sum: u64 = found.iter().map(|(_, p)| u64::from(p.count())).sum();
            if Self::almost_all(seg, skip).is_some_and(|most| biggest >= most || sum >= CROWDED * u64::from(seg.nunits))
                // At best it removes everything.
                || Self::not_worth(seg, left, chunked, weight, 0, skip)
            {
                return Ok(None);
            }
        }
        let Some(runs) = union_postings(seg, &mut found, if text { Self::almost_all(seg, skip) } else { None })? else {
            return Ok(None);
        };
        Ok(Some(if text && !chunked { docs_of(seg, &runs)? } else { runs }))
    }

    /// Documents that may match a plan that must hold within one chunk, as what a line has to contain does, each
    /// with the chunks to check. They come in order, one at a time: the postings are read now, and what each
    /// document needs when it is asked for. Without `alive_only`, documents that were not there at `at` (`None`: the
    /// tip) come too, for a caller that has its own list of what was. `None` instead of the iterator means the index
    /// cannot narrow the search (and it says so without reading much): walk everything.
    pub fn matching_iter(
        &self,
        plan: &Plan,
        at: Option<u32>,
        alive_only: bool,
        skip: Option<u64>,
    ) -> Result<Option<Matches<'_>>> {
        self.check_plan(plan)?;
        // Definition terms point to documents, not chunks.
        let chunked = !defines(plan);
        let mut found = Vec::with_capacity(self.segments.len());
        for s in &self.segments {
            found.push(self.eval(s, plan, chunked, skip)?);
        }
        if found.iter().all(Option::is_none) {
            return Ok(None);
        }
        let mut parts = Vec::with_capacity(found.len());
        for (s, runs) in self.segments.iter().zip(found) {
            let mut stretches = Vec::new();
            match runs {
                None => stretches.push(Stretch { doc: s.base_docs, unit: NO_UNIT, n: s.ndocs }),
                Some(runs) if chunked => {
                    s.stretches(&runs, |unit, doc, n| stretches.push(Stretch { doc, unit, n }))?;
                    stretches.sort_unstable();
                }
                Some(runs) => {
                    stretches.extend(runs.iter().map(|&(a, b)| Stretch { doc: a, unit: NO_UNIT, n: b - a }));
                }
            }
            stretches.retain(|s| s.n > 0);
            parts.push(stretches);
        }
        Ok(Some(Matches {
            index: self,
            at: alive_only.then(|| at.unwrap_or_else(|| self.tip())),
            caches: self.segments.iter().map(|_| Default::default()).collect(),
            parts,
            part: 0,
            next: 0,
            open: BinaryHeap::new(),
            units: Vec::new(),
        }))
    }

    /// Candidates of any time, as runs of ids.
    pub fn matching_runs(&self, plan: &Plan, skip: Option<u64>) -> Result<Vec<(u32, u32)>> {
        self.check_plan(plan)?;
        let mut out = Vec::new();
        for s in &self.segments {
            let all = if s.ndocs == 0 { Vec::new() } else { vec![(s.base_docs, s.base_docs + s.ndocs)] };
            for r in self.eval(s, plan, false, skip)?.unwrap_or(all) {
                push_run(&mut out, r);
            }
        }
        Ok(out)
    }

    /// First and last document of the stretch around `doc` that satisfies the plan and shares its lineage.
    /// A binary document ends the stretch.
    pub fn run_around(&self, plan: &Plan, doc: u32, skip: Option<u64>) -> Result<Option<(u32, u32)>> {
        let runs = self.matching_runs(plan, skip)?;
        let i = runs.partition_point(|r| r.1 <= doc);
        let Some(&(start, end)) = runs.get(i).filter(|r| r.0 <= doc) else { return Ok(None) };
        let me = self.doc(doc)?;
        if me.binary {
            return Ok(None);
        }
        let joins = |d: u32| self.doc(d).map(|d| d.root == me.root && !d.binary);
        let (mut first, mut last) = (doc, doc);
        while first > start && joins(first - 1)? {
            first -= 1;
        }
        while last + 1 < end && joins(last + 1)? {
            last += 1;
        }
        Ok(Some((first, last)))
    }
}
