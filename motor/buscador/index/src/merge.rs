//! Several neighbouring segments into one, renumbered by lineage so versions are neighbours again. It works from
//! the postings alone: no content is read.

use std::cmp::Reverse;
use std::collections::{BinaryHeap, HashMap};
use std::path::Path;
use std::sync::atomic::AtomicBool;

use anyhow::{Result, ensure};

use crate::build::check_stop;
use crate::codec::{Run, damaged, push_run};
use crate::lineage::{DocRef, Found, Lived, Parent, assemble};
use crate::query::Index;
use crate::definitions::DEFINITION;
use crate::segment::Cursor;
use crate::units::{Cut, layout};
use crate::writer::DictWriter;

/// Merges `index.segments()[from..]` into one segment at `out`, which replaces them on top of those below.
pub fn merge(index: &Index, from: usize, out: &Path, stop: Option<&AtomicBool>) -> Result<()> {
    ensure!(from < index.segments.len(), "nothing to merge");
    let segments = &index.segments[from..];
    let (first, last) = (&segments[0], &segments[segments.len() - 1]);
    let base_docs = first.base_docs;
    let total = index.doc_count() - base_docs;

    let mut found = Vec::with_capacity(total as usize);
    let mut binary = Vec::with_capacity(total as usize);
    let mut places: Vec<Box<[u8]>> = Vec::with_capacity(total as usize);
    // Chunks of each document as found, and which of them each old unit is.
    let mut chunks: Vec<Vec<(u32, u64)>> = Vec::with_capacity(total as usize);
    let base_units = first.base_units;
    let mut old_units: Vec<(u32, u32)> = Vec::new();
    let mut lived: Vec<Lived> = Vec::new();
    // Path to the open life it has among the merged ones.
    let mut open: HashMap<String, usize> = HashMap::new();
    let mut closes: Vec<(String, u32)> = Vec::new();
    let doc_ref = |d: u32| if d >= base_docs { DocRef::In((d - base_docs) as usize) } else { DocRef::Below(d) };
    for s in segments {
        check_stop(stop)?;
        let paths = s.all_paths()?;
        let path = |i: u32| paths.get(i as usize).cloned().ok_or_else(damaged);
        for i in 0..s.ndocs {
            let d = s.doc(i)?;
            let parent = match d.parent {
                u32::MAX => Parent::None,
                p if p >= base_docs => {
                    ensure!(p - base_docs < total, damaged());
                    Parent::In((p - base_docs) as usize)
                }
                p => Parent::Below(p),
            };
            binary.push(d.binary);
            places.push(s.places(i)?.unwrap_or_default().into());
            found.push(Found { hash: d.hash, size: d.size, parent, path: path(d.path)?, appear: d.appear });
            chunks.push(match s.chunks_of(i)? {
                Some(list) => list.iter().map(|c| (c.end, c.hash)).collect(),
                // The hash of the only chunk is that of the content.
                None => vec![(d.size as u32, u64::from_le_bytes(d.hash[..8].try_into().unwrap()))],
            });
        }
        let at = old_units.len();
        old_units.resize(at + s.nunits as usize, (0, 0));
        let mut units = Vec::new();
        s.stretches(&[(s.base_units, s.base_units + s.nunits)], |u, d, n| units.push((u, d, n)))?;
        for (unit, doc, n) in units {
            for k in 0..n {
                let chunk = match s.chunks_of(doc + k - s.base_docs)? {
                    Some(list) => list.iter().position(|c| c.unit == unit + k - s.base_units).ok_or_else(damaged)?,
                    None => 0,
                };
                old_units[(unit + k - base_units) as usize] = (doc + k - base_docs, chunk as u32);
            }
        }
        for (p, to) in s.all_closes()? {
            let p = path(p)?;
            match open.remove(&p) {
                Some(i) => lived[i].to = to,
                // It closes something under the merged segments.
                None if first.first_change > 1 => closes.push((p, to)),
                None => {}
            }
        }
        for l in s.all_lives()? {
            if let DocRef::In(i) = doc_ref(l.doc) {
                ensure!(i < total as usize, damaged());
            }
            let p = path(l.path)?;
            if l.to == u32::MAX {
                open.insert(p.clone(), lived.len());
            }
            lived.push(Lived { doc: doc_ref(l.doc), path: p, from: l.from, to: l.to });
        }
    }

    let (mut meta, order) = assemble(
        first.first_change,
        last.last_change,
        base_docs,
        &found,
        lived,
        closes,
        |d| Ok(index.doc(d)?.root),
    )?;
    // Old local position to new global id.
    let mut new_id = vec![0u32; order.len()];
    for (id, &old) in order.iter().enumerate() {
        new_id[old] = base_docs + id as u32;
        meta.docs[id].binary = binary[old];
    }

    // The same layout a build gives.
    let cuts: Vec<Cut> = order
        .iter()
        .enumerate()
        .map(|(id, &old)| Cut {
            parent: match found[old].parent {
                Parent::In(p) => Some((new_id[p] - base_docs) as usize),
                _ => None,
            },
            root: meta.docs[id].root,
            chunks: std::mem::take(&mut chunks[old]),
        })
        .collect();
    let (units, ids_of, starts) = layout(&cuts);
    meta.units = units;
    meta.places = order.iter().map(|&old| std::mem::take(&mut places[old])).collect();
    meta.base_units = base_units;
    meta.text_bytes = segments.iter().map(|s| s.text_bytes).sum();
    let new_unit: Vec<u32> = old_units
        .iter()
        .map(|&(doc, chunk)| {
            let doc = (new_id[doc as usize] - base_docs) as usize;
            let slot = starts[doc] + chunk as usize;
            if slot < starts[doc + 1] { Ok(base_units + ids_of[slot]) } else { Err(damaged()) }
        })
        .collect::<Result<_>>()?;

    let mut covered = Vec::new();
    for s in segments {
        covered.extend(s.covered()?.into_iter().flat_map(|(a, b)| a..b).map(|d| new_id[(d - base_docs) as usize]));
    }
    covered.sort_unstable();
    for d in covered {
        push_run(&mut meta.covered, (d, d + 1));
    }
    let version = segments.iter().map(|s| s.definitions).max().unwrap_or(0);

    let mut cursors: Vec<Cursor> = segments.iter().map(Cursor::new).collect();
    let mut heap = BinaryHeap::new();
    for (i, c) in cursors.iter_mut().enumerate() {
        if let Some(g) = c.peek()? {
            heap.push(Reverse((g, i)));
        }
    }
    let mut dict = DictWriter::new(out, base_docs, base_units)?;
    let (mut old, mut ids, mut runs): (Vec<Run>, Vec<u32>, Vec<Run>) = Default::default();
    while let Some(&Reverse((gram, _))) = heap.peek() {
        check_stop(stop)?;
        ids.clear();
        while let Some(&Reverse((g, i))) = heap.peek()
            && g == gram
        {
            heap.pop();
            let c = &mut cursors[i];
            old.clear();
            c.take(&mut old)?;
            let old_ids = old.iter().flat_map(|&(s, e)| s..e);
            if gram >= DEFINITION {
                ids.extend(old_ids.map(|d| new_id[(d - base_docs) as usize]));
            } else {
                ids.extend(old_ids.map(|u| new_unit[(u - base_units) as usize]));
            }
            if let Some(next) = c.peek()? {
                heap.push(Reverse((next, i)));
            }
        }
        ids.sort_unstable();
        runs.clear();
        for &d in &ids {
            push_run(&mut runs, (d, d + 1));
        }
        dict.push(gram, &runs)?;
    }
    dict.finish(version, &meta)
}
