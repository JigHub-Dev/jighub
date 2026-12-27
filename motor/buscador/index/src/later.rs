//! Definitions after the text: chunk by chunk, each one leaving a valid index. What is at the tip comes first, and
//! the past only if asked for.

use std::collections::HashMap;
use std::time::{Duration, Instant};

use anyhow::{Result, ensure};
use find_grams::Gram;
use find_source::Source;

use crate::build::{BuildOptions, Input, check_stop, extract};
use crate::codec::{Run, damaged, push_run};
use crate::definitions::{DEFINITION, Definitions, analyse};
use crate::query::Index;
use crate::segment::{Cursor, Segment};
use crate::writer::DictWriter;

/// How much one call may do. It always does at least one document.
#[derive(Debug, Clone, Copy)]
pub struct Budget {
    /// Documents, which also bounds the memory of the call. At most 50,000.
    pub docs: usize,
    /// Extraction stops after this; writing the result comes on top.
    pub time: Duration,
}

impl Default for Budget {
    fn default() -> Self {
        Budget { docs: 20_000, time: Duration::from_secs(10) }
    }
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Progress {
    /// Documents analysed by this call.
    pub done: u32,
    /// Documents still to do: those at the tip, or all with `definitions_history`.
    pub left: u32,
    /// Those of them that are at the tip.
    pub left_at_tip: u32,
}

/// Local ids of a segment that already have definitions.
fn covered_ids(seg: &Segment) -> Result<Vec<bool>> {
    let mut covered = vec![false; seg.ndocs as usize];
    for (s, e) in seg.covered()? {
        covered[(s - seg.base_docs) as usize..(e - seg.base_docs) as usize].fill(true);
    }
    Ok(covered)
}

/// The last change in which each document was somewhere, `u32::MAX` if it still is.
fn last_alive(index: &Index) -> Result<Vec<u32>> {
    let mut last = vec![0; index.doc_count() as usize];
    let mut open: HashMap<String, Vec<u32>> = HashMap::new();
    for seg in &index.segments {
        let paths = seg.all_paths()?;
        let path = |i: u32| paths.get(i as usize).ok_or_else(damaged);
        for (p, to) in seg.all_closes()? {
            for doc in open.remove(path(p)?).unwrap_or_default() {
                last[doc as usize] = last[doc as usize].max(to);
            }
        }
        for l in seg.all_lives()? {
            let slot = last.get_mut(l.doc as usize).ok_or_else(damaged)?;
            if l.to == u32::MAX {
                open.entry(path(l.path)?.clone()).or_default().push(l.doc);
            } else {
                *slot = (*slot).max(l.to);
            }
        }
    }
    for doc in open.into_values().flatten() {
        last[doc as usize] = u32::MAX;
    }
    Ok(last)
}

/// Extracts definitions for documents at the tip that lack them (all of them with `opts.definitions_history`) and rewrites their segments in place (each one atomically).
/// Call it until `left` is 0, then open the index again. Once a segment is complete its bytes are those of
/// building it with definitions.
pub fn add_definitions(
    source: &(dyn Source + Sync),
    index: &Index,
    extractor: &dyn Definitions,
    opts: BuildOptions<'_>,
    budget: Budget,
) -> Result<Progress> {
    let version = extractor.version();
    ensure!(version > 0, "the version of an extractor is not zero");
    ensure!(
        index.definitions().is_none_or(|v| v == version),
        "the index has definitions of another version: build it again"
    );
    let deadline = Instant::now().checked_add(budget.time);
    let last = last_alive(index)?;
    let mut covered = Vec::with_capacity(last.len());
    for seg in &index.segments {
        covered.extend(covered_ids(seg)?);
    }
    // At the tip first, then backwards in time.
    let in_scope = |&d: &u32| !covered[d as usize] && (opts.definitions_history || last[d as usize] == u32::MAX);
    let mut wanted: Vec<u32> = (0..last.len() as u32).filter(in_scope).collect();
    wanted.sort_by_key(|&d| (std::cmp::Reverse(last[d as usize]), d));
    let mut left = wanted.len() as u32;
    let mut left_at_tip = wanted.iter().filter(|&&d| last[d as usize] == u32::MAX).count() as u32;
    wanted.truncate(budget.docs.clamp(1, 50_000));

    let mut docs = Vec::with_capacity(wanted.len());
    for &d in &wanted {
        let seg = &index.segments[index.seg_of(d)?];
        let doc = seg.doc(d - seg.base_docs)?;
        let path = seg.path(doc.path)?;
        docs.push((doc.hash, doc.size, doc.binary, path));
    }
    let inputs: Vec<Input> =
        docs.iter().map(|(hash, size, binary, path)| Input { hash: *hash, size: *size, path, skip: *binary, define: true }).collect();

    let mut terms: Vec<(Gram, u32)> = Vec::new();
    let mut places: HashMap<u32, Box<[u8]>> = HashMap::new();
    let mut done = 0;
    extract::<(Vec<Gram>, Box<[u8]>)>(
        source,
        opts.threads.max(1),
        opts.stop,
        &inputs,
        &|| {
            let mut define = extractor.worker();
            Box::new(move |input, content| Ok(Some(analyse(&mut define, input.path, content)?)))
        },
        |i, found| {
            let d = wanted[i];
            let (found, at) = found.unwrap_or_default();
            terms.extend(found.into_iter().map(|t| (t, d)));
            places.insert(d, at);
            covered[d as usize] = true;
            done += 1;
            left -= 1;
            left_at_tip -= u32::from(last[d as usize] == u32::MAX);
            Ok(deadline.is_none_or(|end| Instant::now() < end))
        },
    )?;
    terms.sort_unstable();

    let touched = &wanted[..done as usize];
    for seg in &index.segments {
        let range = seg.base_docs..seg.base_docs + seg.ndocs;
        // Every segment gets the version, even with nothing to analyse, as a build with definitions would.
        let stamp = seg.definitions == 0;
        if stamp || touched.iter().any(|d| range.contains(d)) {
            let mine: Vec<(Gram, u32)> = terms.iter().filter(|t| range.contains(&t.1)).copied().collect();
            let mut runs: Vec<Run> = Vec::new();
            for d in range.filter(|&d| covered[d as usize]) {
                push_run(&mut runs, (d, d + 1));
            }
            rewrite(seg, &mine, &places, runs, version, opts)?;
        }
    }
    Ok(Progress { done, left, left_at_tip })
}

/// The same segment with more definition terms (sorted by term, then document) and places.
fn rewrite(
    seg: &Segment,
    terms: &[(Gram, u32)],
    places: &HashMap<u32, Box<[u8]>>,
    covered: Vec<Run>,
    version: u32,
    opts: BuildOptions<'_>,
) -> Result<()> {
    let mut meta = seg.meta()?;
    meta.covered = covered;
    for (doc, list) in (seg.base_docs..).zip(&mut meta.places) {
        if let Some(new) = places.get(&doc) {
            list.clone_from(new);
        }
    }
    let mut dict = DictWriter::new(&seg.path, seg.base_docs, seg.base_units)?;
    let mut old = Cursor::new(seg);
    let mut new = terms.chunk_by(|a, b| a.0 == b.0).peekable();
    let (mut runs, mut ids): (Vec<Run>, Vec<u32>) = Default::default();
    loop {
        let (a, b) = (old.peek()?, new.peek().map(|g| g[0].0));
        let Some(gram) = a.into_iter().chain(b).min() else { break };
        check_stop(opts.stop)?;
        runs.clear();
        if a == Some(gram) {
            old.take(&mut runs)?;
        }
        if b == Some(gram) {
            ensure!(gram >= DEFINITION, "not a definition term");
            ids.clear();
            ids.extend(runs.iter().flat_map(|&(s, e)| s..e));
            ids.extend(new.next().unwrap_or_default().iter().map(|t| t.1));
            ids.sort_unstable();
            runs.clear();
            for &d in &ids {
                push_run(&mut runs, (d, d + 1));
            }
        }
        dict.push(gram, &runs)?;
    }
    dict.finish(version, &meta)
}
