//! The files at one change, laid out once so that a query does no per document work beyond
//! reading its posting lists.

use std::collections::HashMap;

use anyhow::Result;
use find_index::Index;
use find_source::{Hash, LARGEST, Source};

use crate::{Error, index_error};

const NO_DOC: u32 = u32::MAX;

/// The files that may be searched, in answer order: by the bytes of the path.
pub(crate) struct Tree {
    pub at: u32,
    /// All the paths one after another, and where each ends: one allocation, not one per file.
    names: String,
    ends: Vec<u32>,
    pub hashes: Vec<Hash>,
    pub sizes: Vec<u64>,
    /// Another path has the same content.
    pub shared: Vec<bool>,
    docs: Vec<u32>,
    /// Files of document `d`: `doc_files[doc_start[d]..doc_start[d + 1]]`.
    doc_start: Vec<u32>,
    doc_files: Vec<u32>,
    /// The last change of the files that changed after the index's tip. Empty without an index of this history:
    /// walking it all would only be to tell those changes.
    pub fresh: HashMap<u32, u32>,
    /// Files the index cannot answer for, always checked: the fresh ones and those whose content
    /// it does not have.
    pub unindexed: Vec<u32>,
    /// Every file that may be text.
    pub all: Vec<u32>,
}

impl Tree {
    pub fn build(source: &dyn Source, index: Option<&Index>, foreign: bool, at: u32) -> Result<Tree> {
        let mut changed: HashMap<String, u32> = HashMap::new();
        // Up to where the index knows the paths and changes of this history.
        let known = index.filter(|_| !foreign).map(Index::tip);
        let docs = index.map_or(0, |i| i.doc_count() as usize);
        if let Some(known) = known.filter(|&known| at > known) {
            source
                .changes(known + 1, at, &mut |change, files| {
                    for f in files {
                        if f.to.is_none_or(|(h, _)| Some(h) != f.from) {
                            changed.insert(f.path.clone(), change.id);
                        }
                    }
                    Ok(())
                })
                .map_err(|_| Error::Source)?;
        }
        let mut files = source.files(at).map_err(|_| Error::Source)?;
        files.retain(|f| f.2 <= LARGEST);
        files.sort_unstable_by(|a, b| a.0.cmp(&b.0));

        let n = files.len();
        let mut tree = Tree {
            at,
            names: String::with_capacity(files.iter().map(|f| f.0.len()).sum()),
            ends: Vec::with_capacity(n),
            hashes: Vec::with_capacity(n),
            sizes: Vec::with_capacity(n),
            shared: vec![false; n],
            docs: Vec::with_capacity(n),
            doc_start: vec![0; docs + 1],
            doc_files: Vec::new(),
            fresh: HashMap::new(),
            unindexed: Vec::new(),
            all: Vec::with_capacity(n),
        };
        let mut of_doc: Vec<(u32, u32)> = Vec::with_capacity(n);
        let mut seen: HashMap<Hash, u32> = HashMap::with_capacity(n);
        for (i, (path, hash, size)) in files.into_iter().enumerate() {
            let i = u32::try_from(i)?;
            tree.names.push_str(&path);
            tree.ends.push(u32::try_from(tree.names.len())?);
            tree.hashes.push(hash);
            tree.sizes.push(size);
            if let Some(&first) = seen.get(&hash) {
                tree.shared[first as usize] = true;
                tree.shared[i as usize] = true;
            } else {
                seen.insert(hash, i);
            }
            let fresh = changed.get(&path).copied();
            if let Some(change) = fresh {
                tree.fresh.insert(i, change);
            }
            let doc = match index {
                Some(index) => index.find(&hash).map_err(index_error)?.map(|d| (index, d)),
                None => None,
            };
            tree.docs.push(doc.map_or(NO_DOC, |d| d.1));
            match doc {
                // A binary is never searched.
                Some((index, doc)) if index.is_binary(doc).map_err(index_error)? => continue,
                Some((_, doc)) if fresh.is_none() => of_doc.push((doc, i)),
                _ => tree.unindexed.push(i),
            }
            tree.all.push(i);
        }
        of_doc.sort_unstable();
        for &(doc, _) in &of_doc {
            tree.doc_start[doc as usize + 1] += 1;
        }
        for d in 1..tree.doc_start.len() {
            tree.doc_start[d] += tree.doc_start[d - 1];
        }
        tree.doc_files = of_doc.iter().map(|x| x.1).collect();
        drop((of_doc, seen));
        // Laying it out took several times what is kept: give the rest back.
        find_index::return_freed_memory();
        Ok(tree)
    }

    /// The indexed files with the content of document `doc`.
    pub fn files_of_doc(&self, doc: u32) -> &[u32] {
        let d = doc as usize;
        match self.doc_start.get(d..d + 2) {
            Some(r) => &self.doc_files[r[0] as usize..r[1] as usize],
            None => &[],
        }
    }

    pub fn doc(&self, file: usize) -> Option<u32> {
        Some(self.docs[file]).filter(|&d| d != NO_DOC)
    }

    pub fn len(&self) -> usize {
        self.ends.len()
    }

    /// The position of the first file whose path comes after `path`.
    pub fn past(&self, path: &str) -> u32 {
        let (mut lo, mut hi) = (0, self.len());
        while lo < hi {
            let mid = (lo + hi) / 2;
            if self.path(mid) <= path {
                lo = mid + 1;
            } else {
                hi = mid;
            }
        }
        lo as u32
    }

    pub fn path(&self, file: usize) -> &str {
        let start = file.checked_sub(1).map_or(0, |i| self.ends[i] as usize);
        &self.names[start..self.ends[file] as usize]
    }
}

/// A set of small numbers, which come out in order.
pub(crate) struct Bits(Vec<u64>);

impl Bits {
    pub fn new(below: usize) -> Bits {
        Bits(vec![0; below.div_ceil(64)])
    }

    pub fn set(&mut self, i: u32) {
        self.0[i as usize / 64] |= 1 << (i % 64);
    }

    pub fn has(&self, i: u32) -> bool {
        self.0.get(i as usize / 64).is_some_and(|w| w & (1 << (i % 64)) != 0)
    }

    /// The members from `first` on.
    pub fn from(&self, first: u32) -> Vec<u32> {
        let start = (first as usize / 64).min(self.0.len());
        let count = self.0[start..].iter().map(|w| w.count_ones() as usize).sum();
        let mut out = Vec::with_capacity(count);
        for (i, &word) in self.0.iter().enumerate().skip(start) {
            let mut left = word;
            if i == start {
                left &= !0 << (first % 64);
            }
            while left != 0 {
                out.push(i as u32 * 64 + left.trailing_zeros());
                left &= left - 1;
            }
        }
        out
    }
}
