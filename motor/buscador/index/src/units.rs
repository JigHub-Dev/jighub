//! What the postings of text grams point to. A document is one unit, unless it is big: then it is cut into
//! chunks at line ends, chosen by the content of the lines, so that an edit only moves the cuts around it.
//!
//! Units are numbered lineage by lineage, then strand by strand (a chunk and what became of it from version to
//! version), then by version. So a gram of one part of a big file is still one run over its whole history, and
//! where nothing is big, units are the documents in their order.

use std::collections::{HashMap, VecDeque};

/// Documents longer than this are cut.
const CUT_OVER: usize = 128 << 10;
/// No chunk ends before this, unless it is the last.
const MIN_CHUNK: usize = 32 << 10;
/// What a chunk weighs on average, roughly.
const AVG_CHUNK: usize = 64 << 10;
/// A chunk only grows past this for a single line.
const MAX_CHUNK: usize = 128 << 10;

/// Where each chunk of a content ends. Lines are never split; a binary or a small content is one chunk.
pub fn chunk_ends(content: &[u8]) -> Vec<u32> {
    let end = u32::try_from(content.len()).unwrap_or(u32::MAX);
    if content.len() <= CUT_OVER || content.contains(&0) {
        return vec![end];
    }
    let mut ends = Vec::new();
    let (mut start, mut line) = (0, 0);
    loop {
        // No line that ends before the minimum can cut: go to the last of them.
        let skip = (start + MIN_CHUNK - 1).min(content.len());
        if let Some(at) = content[line.min(skip)..skip].iter().rposition(|&b| b == b'\n') {
            line += at + 1;
        }
        let Some(at) = content[line..].iter().position(|&b| b == b'\n') else { break };
        let next = line + at + 1;
        if next - start > MAX_CHUNK && line > start {
            ends.push(line as u32);
            start = line;
        }
        // The chance of a cut grows with the length of the line, so the average does not depend on it.
        if next - start >= MIN_CHUNK {
            let hash = content[line..next].iter().fold(0xcbf2_9ce4_8422_2325u64, |h, &b| {
                (h ^ u64::from(b)).wrapping_mul(0x0100_0000_01b3)
            });
            if (hash >> 16) % ((AVG_CHUNK - MIN_CHUNK) as u64) < (next - line) as u64 {
                ends.push(next as u32);
                start = next;
            }
        }
        line = next;
    }
    if start < content.len() {
        if content.len() - start > MAX_CHUNK && line > start {
            ends.push(line as u32);
        }
        ends.push(end);
    }
    ends
}

/// The ranges a content is indexed by: what `Hit::ranges` of a query refers to.
pub fn chunks(content: &[u8]) -> Vec<std::ops::Range<usize>> {
    let mut from = 0;
    chunk_ends(content).into_iter().map(|end| std::mem::replace(&mut from, end as usize)..end as usize).collect()
}

/// One chunk of a document that has several.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) struct Chunk {
    /// Local to the segment.
    pub unit: u32,
    pub end: u32,
    pub hash: u64,
}

pub(crate) fn chunk_hash(bytes: &[u8]) -> u64 {
    u64::from_le_bytes(blake3::hash(bytes).as_bytes()[..8].try_into().unwrap())
}

/// How the documents of a segment map to units.
#[derive(Debug, Default, Clone)]
pub(crate) struct Units {
    pub count: u32,
    /// `(first unit, its document)`: up to the next one, units and documents advance together.
    pub pieces: Vec<(u32, u32)>,
    /// Documents with more than one chunk, by local id.
    pub chunked: Vec<(u32, Vec<Chunk>)>,
}

/// A document of a segment, in the order of the numbering.
pub(crate) struct Cut {
    /// Local id of where it came from, if that is in the segment.
    pub parent: Option<usize>,
    pub root: u32,
    /// `(end, hash)` of each chunk.
    pub chunks: Vec<(u32, u64)>,
}

/// The strands of a child, given those of its parent: equal chunks keep theirs, changed ones take over the strand
/// of the chunk that was in their place.
fn align(parent: &[(u32, u64)], strands: &[u32], child: &[(u32, u64)], next: &mut u32) -> Vec<u32> {
    let mut at: HashMap<u64, VecDeque<usize>> = HashMap::new();
    for (j, c) in parent.iter().enumerate() {
        at.entry(c.1).or_default().push_back(j);
    }
    // Matches in order in both.
    let mut matches = Vec::new();
    let mut from = 0;
    for (i, c) in child.iter().enumerate() {
        if let Some(found) = at.get_mut(&c.1) {
            while found.front().is_some_and(|&j| j < from) {
                found.pop_front();
            }
            if let Some(j) = found.pop_front() {
                matches.push((i, j));
                from = j + 1;
            }
        }
    }
    matches.push((child.len(), parent.len()));
    let mut out = Vec::with_capacity(child.len());
    let mut free = 0;
    for (i, j) in matches {
        while out.len() < i {
            if free < j {
                out.push(strands[free]);
                free += 1;
            } else {
                out.push(*next);
                *next += 1;
            }
        }
        if i < child.len() {
            out.push(strands[j]);
            free = j + 1;
        }
    }
    out
}

/// Numbers the units. Also gives the units of every document: those of document `i` are
/// `ids[starts[i]..starts[i + 1]]`.
pub(crate) fn layout(cuts: &[Cut]) -> (Units, Vec<u32>, Vec<usize>) {
    let mut starts = vec![0];
    for c in cuts {
        starts.push(starts[starts.len() - 1] + c.chunks.len());
    }
    let mut strands: Vec<Vec<u32>> = Vec::with_capacity(cuts.len());
    let mut ids = vec![0u32; starts[cuts.len()]];
    let mut units = Units::default();
    let mut first = 0;
    while first < cuts.len() {
        let lineage = cuts[first..].iter().take_while(|c| c.root == cuts[first].root).count();
        let mut next = 0;
        for c in &cuts[first..first + lineage] {
            let own = match c.parent.filter(|&p| p >= first && p < strands.len()) {
                Some(p) => align(&cuts[p].chunks, &strands[p], &c.chunks, &mut next),
                None => {
                    let own = (next..next + c.chunks.len() as u32).collect();
                    next += c.chunks.len() as u32;
                    own
                }
            };
            strands.push(own);
        }
        let mut order: Vec<(u32, u32, u32)> = Vec::new();
        for (doc, own) in strands.iter().enumerate().skip(first) {
            order.extend(own.iter().enumerate().map(|(k, &s)| (s, doc as u32, k as u32)));
        }
        order.sort_unstable();
        for (_, doc, k) in order {
            let unit = units.count;
            ids[starts[doc as usize] + k as usize] = unit;
            if !units.pieces.last().is_some_and(|&(u, d)| u64::from(d) + u64::from(unit - u) == u64::from(doc)) {
                units.pieces.push((unit, doc));
            }
            units.count += 1;
        }
        first += lineage;
    }
    for (doc, c) in cuts.iter().enumerate() {
        if c.chunks.len() > 1 {
            let chunks = c.chunks.iter().zip(&ids[starts[doc]..starts[doc + 1]]);
            let chunks = chunks.map(|(&(end, hash), &unit)| Chunk { unit, end, hash }).collect();
            units.chunked.push((doc as u32, chunks));
        }
    }
    (units, ids, starts)
}
