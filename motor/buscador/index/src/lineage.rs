//! Walks the changes and numbers the documents.

use std::collections::{BTreeMap, HashMap};
use std::sync::atomic::AtomicBool;

use anyhow::Result;
use find_source::{Hash, Source};

use crate::build::check_stop;
use crate::query::Index;
use crate::writer::{Doc, LifeRec, Meta};

/// A document before numbering.
pub(crate) struct Found {
    pub hash: Hash,
    pub size: u64,
    pub parent: Parent,
    pub path: String,
    pub appear: u32,
}

#[derive(Clone, Copy)]
pub(crate) enum Parent {
    None,
    /// Global id of a document below the set being numbered.
    Below(u32),
    /// Index into the set being numbered.
    In(usize),
}

/// Depth first order: roots by first path, children by appearance. Returns the found index of each new id.
pub(crate) fn number(found: &[Found]) -> Vec<usize> {
    let mut children: Vec<Vec<usize>> = vec![Vec::new(); found.len()];
    let mut roots = Vec::new();
    for (i, f) in found.iter().enumerate() {
        match f.parent {
            Parent::In(p) => children[p].push(i),
            _ => roots.push(i),
        }
    }
    roots.sort_by(|&a, &b| (&found[a].path, found[a].appear).cmp(&(&found[b].path, found[b].appear)));
    let mut order = Vec::with_capacity(found.len());
    let mut stack: Vec<usize> = roots.into_iter().rev().collect();
    while let Some(i) = stack.pop() {
        order.push(i);
        children[i].sort_by_key(|&c| std::cmp::Reverse(found[c].appear));
        stack.extend_from_slice(&children[i]);
    }
    order
}

/// A life with its path still a string and its document a `Parent`-like reference.
pub(crate) struct Lived {
    pub doc: DocRef,
    pub path: String,
    pub from: u32,
    pub to: u32,
}

#[derive(Clone, Copy)]
pub(crate) enum DocRef {
    Below(u32),
    In(usize),
}

/// Numbers the documents and builds the tables of a segment that starts after `base_docs` documents.
/// `root_below` gives the lineage of a document under the segment.
pub(crate) fn assemble(
    first_change: u32,
    last_change: u32,
    base_docs: u32,
    found: &[Found],
    lived: Vec<Lived>,
    closes: Vec<(String, u32)>,
    root_below: impl Fn(u32) -> Result<u32>,
) -> Result<(Meta, Vec<usize>)> {
    let order = number(found);
    let mut new_id = vec![0u32; found.len()];
    for (id, &i) in order.iter().enumerate() {
        new_id[i] = base_docs + id as u32;
    }

    let mut paths: BTreeMap<&str, u32> = BTreeMap::new();
    let used = found.iter().map(|f| &f.path).chain(lived.iter().map(|l| &l.path)).chain(closes.iter().map(|c| &c.0));
    for p in used {
        paths.insert(p, 0);
    }
    for (i, id) in paths.values_mut().enumerate() {
        *id = i as u32;
    }

    let mut docs: Vec<Doc> = Vec::with_capacity(found.len());
    for &i in &order {
        let f = &found[i];
        let (parent, root) = match f.parent {
            Parent::None => (u32::MAX, new_id[i]),
            Parent::Below(p) => (p, root_below(p)?),
            // Depth first: the parent is already written.
            Parent::In(p) => (new_id[p], docs[(new_id[p] - base_docs) as usize].root),
        };
        docs.push(Doc {
            hash: f.hash,
            size: f.size,
            parent,
            root,
            appear: f.appear,
            path: paths[f.path.as_str()],
            binary: false,
        });
    }

    let mut lives: Vec<LifeRec> = lived
        .iter()
        .map(|l| LifeRec {
            doc: match l.doc {
                DocRef::Below(d) => d,
                DocRef::In(i) => new_id[i],
            },
            from: l.from,
            path: paths[l.path.as_str()],
            to: l.to,
        })
        .collect();
    lives.sort_unstable();
    let mut closes: Vec<(u32, u32)> = closes.iter().map(|(p, to)| (paths[p.as_str()], *to)).collect();
    closes.sort_unstable();
    let paths = paths.into_keys().map(str::to_owned).collect();
    let meta = Meta { first_change, last_change, base_docs, docs, lives, paths, closes, covered: Vec::new(),
        places: Vec::new(), base_units: 0, units: Default::default(), text_bytes: 0 };
    Ok((meta, order))
}

/// Reads the changes `from..=to` on top of `base`.
pub(crate) fn walk(
    source: &dyn Source,
    base: &Index,
    from: u32,
    to: u32,
    stop: Option<&AtomicBool>,
) -> Result<(Meta, Vec<Hash>)> {
    let base_docs = base.doc_count();
    let mut found: Vec<Found> = Vec::new();
    let mut known: HashMap<Hash, DocRef> = HashMap::new();
    let mut lived: Vec<Lived> = Vec::new();
    // Paths touched in this range: the index of their open life, if any.
    let mut open: HashMap<String, Option<usize>> = HashMap::new();
    let mut closes = Vec::new();

    let lookup = |known: &HashMap<Hash, DocRef>, h: &Hash| -> Result<Option<DocRef>> {
        Ok(match known.get(h) {
            Some(&d) => Some(d),
            None => base.find(h)?.map(DocRef::Below),
        })
    };

    source.changes(from, to, &mut |info, files| {
        check_stop(stop)?;
        for file in files {
            if let (Some(a), Some((b, _))) = (file.from, file.to)
                && a == b
            {
                continue;
            }
            match open.get(&file.path) {
                Some(&Some(i)) => lived[i].to = info.id - 1,
                Some(None) => {}
                // It was open below this range.
                None if from > 1 && (file.from.is_some() || file.to.is_none()) => {
                    closes.push((file.path.clone(), info.id - 1));
                }
                None => {}
            }
            let Some((hash, size)) = file.to else {
                open.insert(file.path.clone(), None);
                continue;
            };
            let doc = match lookup(&known, &hash)? {
                Some(d) => d,
                None => {
                    let parent = match file.from {
                        Some(h) => match lookup(&known, &h)? {
                            Some(DocRef::In(i)) => Parent::In(i),
                            Some(DocRef::Below(d)) => Parent::Below(d),
                            None => Parent::None,
                        },
                        None => Parent::None,
                    };
                    let doc = DocRef::In(found.len());
                    let appear = base_docs + found.len() as u32;
                    found.push(Found { hash, size, parent, path: file.path.clone(), appear });
                    known.insert(hash, doc);
                    doc
                }
            };
            open.insert(file.path.clone(), Some(lived.len()));
            lived.push(Lived { doc, path: file.path.clone(), from: info.id, to: u32::MAX });
        }
        Ok(())
    })?;

    // A path touched twice in one change: the first state never showed.
    lived.retain(|l| l.to >= l.from);
    let (meta, _) = assemble(from, to, base_docs, &found, lived, closes, |d| Ok(base.doc(d)?.root))?;
    let hashes = meta.docs.iter().map(|d| d.hash).collect();
    Ok((meta, hashes))
}
