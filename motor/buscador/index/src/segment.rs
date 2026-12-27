//! Reading one segment.

use std::collections::VecDeque;
use std::path::{Path, PathBuf};

use anyhow::{Result, ensure};
use find_grams::Gram;

use crate::codec::{Reader, Run, damaged, each_run, get_runs, push_run, u32_at, u64_at};
use crate::definitions::DEFINITION;
use crate::file::Checked;
use crate::units::{Chunk, Units};
use crate::writer::{Doc, LifeRec, Meta, PATHS_PER_BLOCK};

pub(crate) const SECTIONS: usize = 16;
pub(crate) const HEADER: usize = 4 + 7 * 4 + (1 + SECTIONS) * 8;
pub(crate) const DOC_RECORD: usize = 52;
pub(crate) const CHUNK_RECORD: usize = 16;
const INDEX_RECORD: usize = 12;
/// In the end offset of the places of a document: it was analysed.
pub(crate) const ANALYSED: u32 = 1 << 31;

#[derive(Debug, Clone, Copy)]
pub(crate) enum Section {
    Dict,
    DictIndex,
    Big,
    Docs,
    ByHash,
    Lives,
    LivesIndex,
    Paths,
    PathsIndex,
    Closes,
    Covered,
    Pieces,
    ChunkIndex,
    Chunks,
    Places,
    /// Per document, where its places end.
    PlaceEnds,
}

/// A posting as found in the dictionary, not decoded.
pub(crate) enum Posting<'a> {
    One(u32),
    Bytes { count: u32, bytes: &'a [u8] },
    Big { count: u32, at: u64, len: u64 },
}

impl Posting<'_> {
    /// Encoded length: how common the gram is, without reading the posting.
    pub(crate) fn weight(&self) -> u64 {
        match self {
            Posting::One(_) => 1,
            Posting::Bytes { bytes, .. } => bytes.len() as u64,
            Posting::Big { len, .. } => *len,
        }
    }

    /// Units (or documents) in it.
    pub(crate) fn count(&self) -> u32 {
        match self {
            Posting::One(_) => 1,
            Posting::Bytes { count, .. } | Posting::Big { count, .. } => *count,
        }
    }
}

pub(crate) struct Segment {
    file: Checked,
    pub(crate) path: PathBuf,
    /// Version of the extractor of definitions, 0 if there are none.
    pub(crate) definitions: u32,
    pub(crate) first_change: u32,
    pub(crate) last_change: u32,
    pub(crate) base_docs: u32,
    pub(crate) ndocs: u32,
    pub(crate) base_units: u32,
    pub(crate) nunits: u32,
    pub(crate) text_bytes: u64,
    npaths: u32,
    /// `(start, length)` of each section.
    sections: [(usize, usize); SECTIONS],
}

impl Segment {
    pub(crate) fn open(path: &Path) -> Result<Segment> {
        let file = Checked::open(path)?;
        let h = file.get(0, HEADER)?;
        let definitions = u32_at(h, 0)?;
        let word = |i: usize| u32_at(h, 4 + 4 * i);
        let long = |i: usize| u64_at(h, 32 + 8 * i);
        let (first_change, last_change, base_docs, ndocs, npaths) = (word(0)?, word(1)?, word(2)?, word(3)?, word(4)?);
        let (base_units, nunits) = (word(5)?, word(6)?);
        let text_bytes = long(0)?;
        let mut sections = [(0, 0); SECTIONS];
        let mut at = HEADER;
        for (i, s) in sections.iter_mut().enumerate() {
            let len = usize::try_from(long(1 + i)?)?;
            *s = (at, len);
            at = at.checked_add(len).ok_or_else(damaged)?;
        }
        let fits = |base: u32, n: u32| base.checked_add(n).is_some_and(|n| n < 1 << 31);
        ensure!(at == file.len() && fits(base_docs, ndocs) && fits(base_units, nunits), damaged());
        let seg = Segment {
            file,
            path: path.to_owned(),
            definitions,
            first_change,
            last_change,
            base_docs,
            ndocs,
            base_units,
            nunits,
            text_bytes,
            npaths,
            sections,
        };
        ensure!(
            seg.len(Section::Docs) == ndocs as usize * DOC_RECORD
                && seg.len(Section::ByHash) == ndocs as usize * 4
                && seg.len(Section::DictIndex).is_multiple_of(INDEX_RECORD)
                && seg.len(Section::LivesIndex).is_multiple_of(8)
                && seg.len(Section::PathsIndex) == (npaths as usize).div_ceil(PATHS_PER_BLOCK) * 4
                && seg.len(Section::Closes).is_multiple_of(8)
                && seg.len(Section::Pieces).is_multiple_of(8)
                && seg.len(Section::ChunkIndex).is_multiple_of(12)
                && seg.len(Section::Chunks).is_multiple_of(CHUNK_RECORD)
                && seg.len(Section::PlaceEnds) == ndocs as usize * 4
                && nunits >= ndocs,
            damaged()
        );
        Ok(seg)
    }

    /// Reads and checks the whole file.
    pub(crate) fn verify(&self) -> Result<()> {
        self.file.verify()
    }

    /// Version of the extractor of definitions, if it has them.
    pub(crate) fn definitions(&self) -> Option<u32> {
        (self.definitions != 0).then_some(self.definitions)
    }

    fn len(&self, s: Section) -> usize {
        self.sections[s as usize].1
    }

    /// `len` bytes at `at` inside a section.
    fn get(&self, s: Section, at: usize, len: usize) -> Result<&[u8]> {
        let (start, size) = self.sections[s as usize];
        ensure!(at.checked_add(len).is_some_and(|e| e <= size), damaged());
        self.file.get(start + at, len)
    }

    fn u32(&self, s: Section, at: usize) -> Result<u32> {
        u32_at(self.get(s, at, 4)?, 0)
    }

    /// The `i`th block of a section, delimited by the offsets its index holds.
    fn dict_block(&self, i: usize) -> Result<(Gram, &[u8])> {
        let rec = self.get(Section::DictIndex, i * INDEX_RECORD, INDEX_RECORD)?;
        let from = usize::try_from(u64_at(rec, 4)?)?;
        let to = if (i + 1) * INDEX_RECORD < self.len(Section::DictIndex) {
            usize::try_from(u64_at(self.get(Section::DictIndex, (i + 1) * INDEX_RECORD + 4, 8)?, 0)?)?
        } else {
            self.len(Section::Dict)
        };
        Ok((u32_at(rec, 0)?, self.get(Section::Dict, from, to.checked_sub(from).ok_or_else(damaged)?)?))
    }

    pub(crate) fn blocks(&self) -> usize {
        self.len(Section::DictIndex) / INDEX_RECORD
    }

    /// Calls `f` with the grams of block `i` in order until it returns false.
    pub(crate) fn scan_block<'a>(&'a self, i: usize, mut f: impl FnMut(Gram, Posting<'a>) -> bool) -> Result<()> {
        let (first, block) = self.dict_block(i)?;
        let mut r = Reader::new(block);
        let mut gram = u64::from(first);
        let mut start = true;
        while !r.is_empty() {
            let delta = r.varint()?;
            if !start {
                gram = gram.checked_add(delta).and_then(|g| g.checked_add(1)).ok_or_else(damaged)?;
            }
            start = false;
            let v = r.varint()?;
            let posting = if v & 1 == 1 {
                Posting::One(u32::try_from(v >> 1).map_err(|_| damaged())?)
            } else {
                let count = r.u32v()?;
                if v & 2 == 2 {
                    Posting::Big { count, at: r.varint()?, len: v >> 2 }
                } else {
                    Posting::Bytes { count, bytes: r.bytes(usize::try_from(v >> 2)?)? }
                }
            };
            if !f(u32::try_from(gram).map_err(|_| damaged())?, posting) {
                break;
            }
        }
        Ok(())
    }

    fn first_gram(&self, block: usize) -> Result<Gram> {
        u32_at(self.get(Section::DictIndex, block * INDEX_RECORD, 4)?, 0)
    }

    /// The postings of those of `grams` (sorted, no repeats) that are in the dictionary. Grams that share a block
    /// are read in one pass over it.
    pub(crate) fn find_many(&self, grams: &[Gram]) -> Result<Vec<(Gram, Posting<'_>)>> {
        let mut found = Vec::new();
        let (mut i, mut block) = (0, 0);
        while i < grams.len() {
            // The last block that starts at or before this gram, looking from the previous one on.
            let (mut lo, mut hi) = (block, self.blocks());
            while lo < hi {
                let mid = (lo + hi) / 2;
                if self.first_gram(mid)? <= grams[i] {
                    lo = mid + 1;
                } else {
                    hi = mid;
                }
            }
            if lo == 0 {
                i += 1;
                continue;
            }
            block = lo - 1;
            let next = if lo < self.blocks() { u64::from(self.first_gram(lo)?) } else { u64::MAX };
            let end = i + grams[i..].partition_point(|&g| u64::from(g) < next);
            // Damaged tables must not stall the loop.
            ensure!(end > i, damaged());
            self.scan_block(block, |g, p| {
                while i < end && grams[i] < g {
                    i += 1;
                }
                if i < end && grams[i] == g {
                    found.push((g, p));
                    i += 1;
                }
                i < end
            })?;
            i = end;
        }
        Ok(found)
    }

    /// `(first id, one past the last)` a gram may point to: documents for definition terms, else units.
    pub(crate) fn ids(&self, gram: Gram) -> (u32, u32) {
        if gram >= DEFINITION {
            (self.base_docs, self.base_docs + self.ndocs)
        } else {
            (self.base_units, self.base_units + self.nunits)
        }
    }

    /// Decodes a posting into runs of global ids, appending to runs that end before it starts.
    pub(crate) fn runs(&self, gram: Gram, posting: &Posting<'_>, out: &mut Vec<Run>) -> Result<()> {
        self.each_run(gram, posting, |run| push_run(out, run))
    }

    /// Calls `f` with the runs of a posting, in order.
    #[inline]
    pub(crate) fn each_run(&self, gram: Gram, posting: &Posting<'_>, mut f: impl FnMut(Run)) -> Result<()> {
        let (base, limit) = self.ids(gram);
        match *posting {
            Posting::One(d) => {
                ensure!(d < limit - base, damaged());
                f((base + d, base + d + 1));
                Ok(())
            }
            Posting::Bytes { bytes, .. } => each_run(bytes, base, limit, f),
            Posting::Big { at, len, .. } => {
                let bytes = self.get(Section::Big, usize::try_from(at)?, usize::try_from(len)?)?;
                each_run(bytes, base, limit, f)
            }
        }
    }

    fn piece(&self, i: usize) -> Result<(u32, u32)> {
        Ok((self.u32(Section::Pieces, i * 8)?, self.u32(Section::Pieces, i * 8 + 4)?))
    }

    /// Calls `f` for every stretch of `runs` (global unit ids, in order) whose documents are consecutive, with the
    /// first unit, the first document (both global) and the length.
    pub(crate) fn stretches(&self, runs: &[Run], mut f: impl FnMut(u32, u32, u32)) -> Result<()> {
        let pieces = self.len(Section::Pieces) / 8;
        let mut after = 0;
        for &(from, to) in runs {
            let (mut unit, end) = (from - self.base_units, to - self.base_units);
            // The last piece that starts at or before the run: from the previous one on, in ever longer steps, as
            // it is mostly near.
            let (mut lo, mut hi) = (after, after + 1);
            while hi < pieces && self.u32(Section::Pieces, hi * 8)? <= unit {
                (lo, hi) = (hi + 1, hi + 1 + 2 * (hi - after));
            }
            hi = hi.min(pieces);
            while lo < hi {
                let mid = (lo + hi) / 2;
                if self.u32(Section::Pieces, mid * 8)? <= unit {
                    lo = mid + 1;
                } else {
                    hi = mid;
                }
            }
            ensure!(lo > 0, damaged());
            let mut i = lo - 1;
            after = i;
            while unit < end {
                let (first, doc) = self.piece(i)?;
                let next = if i + 1 < pieces { self.piece(i + 1)?.0 } else { self.nunits };
                let n = next.min(end).checked_sub(unit).filter(|&n| n > 0).ok_or_else(damaged)?;
                let doc = unit.checked_sub(first).and_then(|d| doc.checked_add(d)).ok_or_else(damaged)?;
                ensure!(doc.checked_add(n).is_some_and(|e| e <= self.ndocs), damaged());
                f(self.base_units + unit, self.base_docs + doc, n);
                unit += n;
                i += 1;
            }
        }
        Ok(())
    }

    fn chunk_list(&self, record: usize) -> Result<(u32, Vec<Chunk>)> {
        let doc = self.u32(Section::ChunkIndex, record * 12)?;
        let first = self.u32(Section::ChunkIndex, record * 12 + 4)? as usize;
        let n = self.u32(Section::ChunkIndex, record * 12 + 8)? as usize;
        let bytes = self.get(Section::Chunks, first * CHUNK_RECORD, n.saturating_mul(CHUNK_RECORD))?;
        let chunks = bytes.as_chunks::<CHUNK_RECORD>().0.iter();
        let chunks = chunks.map(|c| Ok(Chunk { unit: u32_at(c, 0)?, end: u32_at(c, 4)?, hash: u64_at(c, 8)? }));
        Ok((doc, chunks.collect::<Result<_>>()?))
    }

    /// The chunks of a document (local id) that has several.
    pub(crate) fn chunks_of(&self, doc: u32) -> Result<Option<Vec<Chunk>>> {
        let (mut lo, mut hi) = (0, self.len(Section::ChunkIndex) / 12);
        while lo < hi {
            let mid = (lo + hi) / 2;
            match self.u32(Section::ChunkIndex, mid * 12)?.cmp(&doc) {
                std::cmp::Ordering::Less => lo = mid + 1,
                std::cmp::Ordering::Greater => hi = mid,
                std::cmp::Ordering::Equal => return Ok(Some(self.chunk_list(mid)?.1)),
            }
        }
        Ok(None)
    }

    pub(crate) fn units(&self) -> Result<Units> {
        Ok(Units {
            count: self.nunits,
            pieces: (0..self.len(Section::Pieces) / 8).map(|i| self.piece(i)).collect::<Result<_>>()?,
            chunked: (0..self.len(Section::ChunkIndex) / 12).map(|i| self.chunk_list(i)).collect::<Result<_>>()?,
        })
    }

    /// The document with local id `i`.
    pub(crate) fn doc(&self, i: u32) -> Result<Doc> {
        let r = self.get(Section::Docs, i as usize * DOC_RECORD, DOC_RECORD)?;
        let appear = u32_at(r, 44)?;
        Ok(Doc {
            hash: r[..32].try_into().unwrap(),
            size: u64::from(u32_at(r, 32)?),
            parent: u32_at(r, 36)?,
            root: u32_at(r, 40)?,
            appear: appear & !(1 << 31),
            path: u32_at(r, 48)?,
            binary: appear >> 31 == 1,
        })
    }

    /// The places of a document (local id) as written, `None` if it was not analysed.
    pub(crate) fn places(&self, i: u32) -> Result<Option<&[u8]>> {
        let end = self.u32(Section::PlaceEnds, i as usize * 4)?;
        if end & ANALYSED == 0 {
            return Ok(None);
        }
        let start = match i {
            0 => 0,
            _ => self.u32(Section::PlaceEnds, (i as usize - 1) * 4)? & !ANALYSED,
        };
        let len = (end & !ANALYSED).checked_sub(start).ok_or_else(damaged)?;
        Ok(Some(self.get(Section::Places, start as usize, len as usize)?))
    }

    /// Local id of the document with this content.
    pub(crate) fn find_hash(&self, hash: &[u8; 32]) -> Result<Option<u32>> {
        let (mut lo, mut hi) = (0, self.ndocs as usize);
        while lo < hi {
            let mid = (lo + hi) / 2;
            let i = self.u32(Section::ByHash, mid * 4)?;
            ensure!(i < self.ndocs, damaged());
            match self.get(Section::Docs, i as usize * DOC_RECORD, 32)?.cmp(&hash[..]) {
                std::cmp::Ordering::Less => lo = mid + 1,
                std::cmp::Ordering::Greater => hi = mid,
                std::cmp::Ordering::Equal => return Ok(Some(i)),
            }
        }
        Ok(None)
    }

    fn lives_block(&self, i: usize, out: &mut Vec<LifeRec>) -> Result<()> {
        let n = self.len(Section::LivesIndex) / 8;
        let mut doc = self.u32(Section::LivesIndex, i * 8)?;
        let from = self.u32(Section::LivesIndex, i * 8 + 4)? as usize;
        let to = if i + 1 < n { self.u32(Section::LivesIndex, i * 8 + 12)? as usize } else { self.len(Section::Lives) };
        let mut r = Reader::new(self.get(Section::Lives, from, to.checked_sub(from).ok_or_else(damaged)?)?);
        while !r.is_empty() {
            doc = doc.checked_add(r.u32v()?).ok_or_else(damaged)?;
            let (path, from, span) = (r.u32v()?, r.u32v()?, r.u32v()?);
            let to = match span {
                0 => u32::MAX,
                n => from.checked_add(n - 1).ok_or_else(damaged)?,
            };
            out.push(LifeRec { doc, from, path, to });
        }
        Ok(())
    }

    /// Appends the lives this segment records for a global document id.
    pub(crate) fn lives_of(&self, doc: u32, cache: &mut LivesCache, out: &mut Vec<LifeRec>) -> Result<()> {
        let (mut lo, mut hi) = (0, self.len(Section::LivesIndex) / 8);
        while lo < hi {
            let mid = (lo + hi) / 2;
            if self.u32(Section::LivesIndex, mid * 8)? <= doc {
                lo = mid + 1;
            } else {
                hi = mid;
            }
        }
        if lo == 0 {
            return Ok(());
        }
        if cache.block != Some(lo - 1) {
            cache.lives.clear();
            cache.block = None;
            self.lives_block(lo - 1, &mut cache.lives)?;
            cache.block = Some(lo - 1);
        }
        let start = cache.lives.partition_point(|l| l.doc < doc);
        out.extend(cache.lives[start..].iter().take_while(|l| l.doc == doc));
        Ok(())
    }

    pub(crate) fn all_lives(&self) -> Result<Vec<LifeRec>> {
        let mut out = Vec::new();
        for i in 0..self.len(Section::LivesIndex) / 8 {
            self.lives_block(i, &mut out)?;
        }
        Ok(out)
    }

    /// Paths of block `b`, from its start up to and including `upto` entries.
    fn path_block(&self, b: usize, mut f: impl FnMut(usize, &[u8]) -> bool) -> Result<()> {
        let from = self.u32(Section::PathsIndex, b * 4)? as usize;
        let to = if (b + 1) * 4 < self.len(Section::PathsIndex) {
            self.u32(Section::PathsIndex, (b + 1) * 4)? as usize
        } else {
            self.len(Section::Paths)
        };
        let mut r = Reader::new(self.get(Section::Paths, from, to.checked_sub(from).ok_or_else(damaged)?)?);
        let mut path = Vec::new();
        let mut i = b * PATHS_PER_BLOCK;
        while !r.is_empty() {
            let shared = usize::try_from(r.varint()?)?;
            let rest = usize::try_from(r.varint()?)?;
            ensure!(shared <= path.len(), damaged());
            path.truncate(shared);
            path.extend_from_slice(r.bytes(rest)?);
            if !f(i, &path) {
                break;
            }
            i += 1;
        }
        Ok(())
    }

    pub(crate) fn path(&self, id: u32) -> Result<String> {
        ensure!(id < self.npaths, damaged());
        let mut found = None;
        self.path_block(id as usize / PATHS_PER_BLOCK, |i, p| {
            if i == id as usize {
                found = Some(String::from_utf8_lossy(p).into_owned());
            }
            i < id as usize
        })?;
        found.ok_or_else(damaged)
    }

    pub(crate) fn all_paths(&self) -> Result<Vec<String>> {
        let mut out = Vec::with_capacity(self.npaths.min(1 << 20) as usize);
        for b in 0..self.len(Section::PathsIndex) / 4 {
            self.path_block(b, |_, p| {
                out.push(String::from_utf8_lossy(p).into_owned());
                true
            })?;
        }
        ensure!(out.len() == self.npaths as usize, damaged());
        Ok(out)
    }

    fn path_id(&self, path: &str) -> Result<Option<u32>> {
        let blocks = self.len(Section::PathsIndex) / 4;
        let (mut lo, mut hi) = (0, blocks);
        while lo < hi {
            let mid = (lo + hi) / 2;
            let mut less_or_equal = false;
            self.path_block(mid, |_, p| {
                less_or_equal = p <= path.as_bytes();
                false
            })?;
            if less_or_equal {
                lo = mid + 1;
            } else {
                hi = mid;
            }
        }
        if lo == 0 {
            return Ok(None);
        }
        let mut found = None;
        self.path_block(lo - 1, |i, p| {
            if p == path.as_bytes() {
                found = Some(i as u32);
            }
            p < path.as_bytes()
        })?;
        Ok(found)
    }

    pub(crate) fn all_closes(&self) -> Result<Vec<(u32, u32)>> {
        let b = self.get(Section::Closes, 0, self.len(Section::Closes))?;
        b.as_chunks::<8>().0.iter().map(|c| Ok((u32_at(c, 0)?, u32_at(c, 4)?))).collect()
    }

    /// When this segment closes a path that was open below it.
    pub(crate) fn close_of(&self, path: &str) -> Result<Option<u32>> {
        if self.len(Section::Closes) == 0 {
            return Ok(None);
        }
        let Some(id) = self.path_id(path)? else { return Ok(None) };
        let (mut lo, mut hi) = (0, self.len(Section::Closes) / 8);
        while lo < hi {
            let mid = (lo + hi) / 2;
            let p = self.u32(Section::Closes, mid * 8)?;
            match p.cmp(&id) {
                std::cmp::Ordering::Less => lo = mid + 1,
                std::cmp::Ordering::Greater => hi = mid,
                std::cmp::Ordering::Equal => return Ok(Some(self.u32(Section::Closes, mid * 8 + 4)?)),
            }
        }
        Ok(None)
    }
}

/// The last lives block decoded: candidates come sorted, so they mostly share it.
#[derive(Default)]
pub(crate) struct LivesCache {
    block: Option<usize>,
    lives: Vec<LifeRec>,
}

impl Segment {
    /// The documents whose definitions are indexed, as runs of global ids.
    pub(crate) fn covered(&self) -> Result<Vec<Run>> {
        let mut out = Vec::new();
        let bytes = self.get(Section::Covered, 0, self.len(Section::Covered))?;
        get_runs(bytes, self.base_docs, self.base_docs + self.ndocs, &mut out)?;
        Ok(out)
    }

    /// Everything but the grams, as it was written.
    pub(crate) fn meta(&self) -> Result<Meta> {
        Ok(Meta {
            first_change: self.first_change,
            last_change: self.last_change,
            base_docs: self.base_docs,
            docs: (0..self.ndocs).map(|i| self.doc(i)).collect::<Result<_>>()?,
            lives: self.all_lives()?,
            paths: self.all_paths()?,
            closes: self.all_closes()?,
            covered: self.covered()?,
            places: (0..self.ndocs).map(|i| Ok(self.places(i)?.unwrap_or_default().into())).collect::<Result<_>>()?,
            base_units: self.base_units,
            units: self.units()?,
            text_bytes: self.text_bytes,
        })
    }
}

/// The grams of a segment in order, one block in memory at a time.
pub(crate) struct Cursor<'a> {
    seg: &'a Segment,
    block: usize,
    entries: VecDeque<(Gram, Posting<'a>)>,
}

impl<'a> Cursor<'a> {
    pub fn new(seg: &'a Segment) -> Self {
        Cursor { seg, block: 0, entries: VecDeque::new() }
    }

    pub fn peek(&mut self) -> Result<Option<Gram>> {
        while self.entries.is_empty() && self.block < self.seg.blocks() {
            let entries = &mut self.entries;
            self.seg.scan_block(self.block, |g, p| {
                entries.push_back((g, p));
                true
            })?;
            self.block += 1;
        }
        Ok(self.entries.front().map(|e| e.0))
    }

    /// Appends the runs of the gram `peek` gave and moves past it.
    pub fn take(&mut self, runs: &mut Vec<Run>) -> Result<()> {
        let (gram, posting) = self.entries.pop_front().ok_or_else(damaged)?;
        self.seg.runs(gram, &posting, runs)
    }
}
