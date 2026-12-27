//! Writes a segment. Grams arrive in increasing order and go straight to disk.
//!
//! Data: a header, then the sections of `segment::Section` in order.
//! Dictionary entry: `gram - previous - 1`, then `v`:
//!   `v & 1`: one id, `v >> 1`; nothing else follows.
//!   otherwise a posting of `v >> 2` bytes and the number of ids in it, followed by its offset in the big
//!   section if `v & 2`, or else by the bytes themselves.
//! Ids are units for the grams of the text and documents for definition terms, local to the segment.

use std::fs::{self, File};
use std::io::{BufWriter, Write};
use std::path::{Path, PathBuf};

use anyhow::{Context, Result, ensure};
use find_grams::Gram;

use crate::codec::{self, Run, put};
use crate::definitions::DEFINITION;
use crate::units::Units;
use crate::file::CheckedWriter;
use crate::segment::{ANALYSED, CHUNK_RECORD, DOC_RECORD, HEADER, SECTIONS, Section};

const BLOCK: usize = 4096;
/// Postings longer than this live outside their block.
pub(crate) const INLINE_MAX: usize = 256;
pub(crate) const LIVES_PER_BLOCK: usize = 64;
pub(crate) const PATHS_PER_BLOCK: usize = 16;

/// A document as written.
#[derive(Debug, Clone)]
pub(crate) struct Doc {
    pub hash: [u8; 32],
    pub size: u64,
    /// Global id, `u32::MAX` for none.
    pub parent: u32,
    /// Global id of the first document of its lineage.
    pub root: u32,
    /// Order of first appearance in the whole history.
    pub appear: u32,
    /// Index into the path table: where it first appeared.
    pub path: u32,
    pub binary: bool,
}

/// `path` indexes the path table; `to == u32::MAX` means open.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub(crate) struct LifeRec {
    pub doc: u32,
    pub from: u32,
    pub path: u32,
    pub to: u32,
}

/// Everything in a segment but the grams.
pub(crate) struct Meta {
    pub first_change: u32,
    pub last_change: u32,
    pub base_docs: u32,
    pub docs: Vec<Doc>,
    /// Sorted.
    pub lives: Vec<LifeRec>,
    /// Sorted, no duplicates.
    pub paths: Vec<String>,
    /// `(path, last change)`, sorted by path.
    pub closes: Vec<(u32, u32)>,
    /// Documents (global ids) whose definitions are indexed.
    pub covered: Vec<Run>,
    /// The places of each document as written; those not there have none.
    pub places: Vec<Box<[u8]>>,
    /// Units of the segments below.
    pub base_units: u32,
    pub units: Units,
    /// Bytes of the documents that are not binary.
    pub text_bytes: u64,
}

pub(crate) struct DictWriter {
    base_docs: u32,
    base_units: u32,
    out: PathBuf,
    dict: BufWriter<File>,
    big: BufWriter<File>,
    dict_len: u64,
    big_len: u64,
    index: Vec<u8>,
    block: Vec<u8>,
    block_first: Gram,
    prev: Gram,
    last: Option<Gram>,
    buf: Vec<u8>,
}

pub(crate) fn temp(out: &Path, suffix: &str) -> PathBuf {
    let mut name = out.as_os_str().to_owned();
    name.push(format!(".{}.{suffix}", std::process::id()));
    name.into()
}

impl DictWriter {
    pub fn new(out: &Path, base_docs: u32, base_units: u32) -> Result<DictWriter> {
        Ok(DictWriter {
            base_docs,
            base_units,
            out: out.to_owned(),
            dict: BufWriter::new(File::create(temp(out, "dict"))?),
            big: BufWriter::new(File::create(temp(out, "big"))?),
            dict_len: 0,
            big_len: 0,
            index: Vec::new(),
            block: Vec::with_capacity(BLOCK + INLINE_MAX + 16),
            block_first: 0,
            prev: 0,
            last: None,
            buf: Vec::new(),
        })
    }

    /// Adds a gram with its units or documents (global ids, not empty).
    pub fn push(&mut self, gram: Gram, runs: &[Run]) -> Result<()> {
        ensure!(self.last.is_none_or(|l| l < gram), "grams out of order");
        self.last = Some(gram);
        let first = self.block.is_empty();
        if first {
            self.block_first = gram;
        }
        put(&mut self.block, if first { 0 } else { u64::from(gram - self.prev - 1) });
        self.prev = gram;
        let base = if gram >= DEFINITION { self.base_docs } else { self.base_units };
        if let [(s, e)] = *runs
            && e - s == 1
        {
            put(&mut self.block, u64::from(s - base) << 1 | 1);
        } else {
            self.buf.clear();
            codec::put_runs(&mut self.buf, base, runs);
            let n = self.buf.len() as u64;
            let count = runs.iter().map(|&(s, e)| u64::from(e - s)).sum();
            if self.buf.len() > INLINE_MAX {
                put(&mut self.block, n << 2 | 2);
                put(&mut self.block, count);
                put(&mut self.block, self.big_len);
                self.big.write_all(&self.buf)?;
                self.big_len += n;
            } else {
                put(&mut self.block, n << 2);
                put(&mut self.block, count);
                self.block.extend_from_slice(&self.buf);
            }
        }
        if self.block.len() >= BLOCK {
            self.flush_block()?;
        }
        Ok(())
    }

    fn flush_block(&mut self) -> Result<()> {
        if !self.block.is_empty() {
            self.index.extend_from_slice(&self.block_first.to_le_bytes());
            self.index.extend_from_slice(&self.dict_len.to_le_bytes());
            self.dict.write_all(&self.block)?;
            self.dict_len += self.block.len() as u64;
            self.block.clear();
        }
        Ok(())
    }

    /// Puts the segment together and renames it into place.
    pub fn finish(mut self, definitions: u32, meta: &Meta) -> Result<()> {
        self.flush_block()?;
        self.dict.flush()?;
        self.big.flush()?;

        let mut docs = Vec::with_capacity(meta.docs.len() * DOC_RECORD);
        for d in &meta.docs {
            docs.extend_from_slice(&d.hash);
            docs.extend_from_slice(&u32::try_from(d.size).unwrap_or(u32::MAX).to_le_bytes());
            docs.extend_from_slice(&d.parent.to_le_bytes());
            docs.extend_from_slice(&d.root.to_le_bytes());
            docs.extend_from_slice(&(d.appear | u32::from(d.binary) << 31).to_le_bytes());
            docs.extend_from_slice(&d.path.to_le_bytes());
        }

        let mut by_hash: Vec<u32> = (0..meta.docs.len() as u32).collect();
        by_hash.sort_unstable_by_key(|&i| meta.docs[i as usize].hash);
        let by_hash: Vec<u8> = by_hash.iter().flat_map(|i| i.to_le_bytes()).collect();

        let (mut lives, mut lives_index) = (Vec::new(), Vec::new());
        let (mut in_block, mut prev_doc) = (0usize, 0u32);
        for (i, l) in meta.lives.iter().enumerate() {
            // A document never spans two blocks.
            if i == 0 || (in_block >= LIVES_PER_BLOCK && l.doc != prev_doc) {
                lives_index.extend_from_slice(&l.doc.to_le_bytes());
                lives_index.extend_from_slice(&(lives.len() as u32).to_le_bytes());
                (in_block, prev_doc) = (0, l.doc);
            }
            put(&mut lives, u64::from(l.doc - prev_doc));
            put(&mut lives, u64::from(l.path));
            put(&mut lives, u64::from(l.from));
            put(&mut lives, if l.to == u32::MAX { 0 } else { u64::from(l.to - l.from) + 1 });
            prev_doc = l.doc;
            in_block += 1;
        }

        let (mut paths, mut paths_index) = (Vec::new(), Vec::new());
        let mut prev: &[u8] = b"";
        for (i, p) in meta.paths.iter().enumerate() {
            let p = p.as_bytes();
            if i % PATHS_PER_BLOCK == 0 {
                paths_index.extend_from_slice(&(paths.len() as u32).to_le_bytes());
                prev = b"";
            }
            let shared = prev.iter().zip(p).take_while(|(a, b)| a == b).count();
            put(&mut paths, shared as u64);
            put(&mut paths, (p.len() - shared) as u64);
            paths.extend_from_slice(&p[shared..]);
            prev = p;
        }

        let closes: Vec<u8> =
            meta.closes.iter().flat_map(|&(p, to)| [p.to_le_bytes(), to.to_le_bytes()]).flatten().collect();

        let mut covered = Vec::new();
        codec::put_runs(&mut covered, self.base_docs, &meta.covered);

        let pieces: Vec<u8> =
            meta.units.pieces.iter().flat_map(|&(u, d)| [u.to_le_bytes(), d.to_le_bytes()]).flatten().collect();
        let (mut chunk_index, mut chunks) = (Vec::new(), Vec::new());
        for (doc, list) in &meta.units.chunked {
            for v in [*doc, (chunks.len() / CHUNK_RECORD) as u32, list.len() as u32] {
                chunk_index.extend_from_slice(&v.to_le_bytes());
            }
            for c in list {
                chunks.extend_from_slice(&c.unit.to_le_bytes());
                chunks.extend_from_slice(&c.end.to_le_bytes());
                chunks.extend_from_slice(&c.hash.to_le_bytes());
            }
        }

        let (mut places, mut place_ends) = (Vec::new(), Vec::with_capacity(meta.docs.len() * 4));
        let mut analysed = meta.covered.iter().peekable();
        for i in 0..meta.docs.len() {
            let id = self.base_docs + i as u32;
            while analysed.next_if(|r| r.1 <= id).is_some() {}
            let bit = if analysed.peek().is_some_and(|r| r.0 <= id) { ANALYSED } else { 0 };
            if let Some(of_doc) = meta.places.get(i) {
                places.extend_from_slice(of_doc);
            }
            let end = u32::try_from(places.len()).ok().filter(|&e| e < ANALYSED).context("too many definitions")?;
            place_ends.extend_from_slice(&(end | bit).to_le_bytes());
        }

        let mut lengths = [0u64; SECTIONS];
        lengths[Section::Places as usize] = places.len() as u64;
        lengths[Section::PlaceEnds as usize] = place_ends.len() as u64;
        lengths[Section::Covered as usize] = covered.len() as u64;
        lengths[Section::Pieces as usize] = pieces.len() as u64;
        lengths[Section::ChunkIndex as usize] = chunk_index.len() as u64;
        lengths[Section::Chunks as usize] = chunks.len() as u64;
        lengths[Section::Dict as usize] = self.dict_len;
        lengths[Section::DictIndex as usize] = self.index.len() as u64;
        lengths[Section::Big as usize] = self.big_len;
        lengths[Section::Docs as usize] = docs.len() as u64;
        lengths[Section::ByHash as usize] = by_hash.len() as u64;
        lengths[Section::Lives as usize] = lives.len() as u64;
        lengths[Section::LivesIndex as usize] = lives_index.len() as u64;
        lengths[Section::Paths as usize] = paths.len() as u64;
        lengths[Section::PathsIndex as usize] = paths_index.len() as u64;
        lengths[Section::Closes as usize] = closes.len() as u64;

        let mut header = Vec::with_capacity(HEADER);
        header.extend_from_slice(&definitions.to_le_bytes());
        let words = [meta.first_change, meta.last_change, meta.base_docs, meta.docs.len() as u32];
        for v in words.into_iter().chain([meta.paths.len() as u32, meta.base_units, meta.units.count]) {
            header.extend_from_slice(&v.to_le_bytes());
        }
        for v in [meta.text_bytes].into_iter().chain(lengths) {
            header.extend_from_slice(&v.to_le_bytes());
        }
        assert_eq!(header.len(), HEADER);

        let partial = temp(&self.out, "partial");
        let mut w = CheckedWriter::create(&partial)?;
        w.write(&header)?;
        w.copy(&temp(&self.out, "dict"))?;
        w.write(&self.index)?;
        w.copy(&temp(&self.out, "big"))?;
        for s in [&docs, &by_hash, &lives, &lives_index, &paths, &paths_index, &closes, &covered, &pieces] {
            w.write(s)?;
        }
        for s in [&chunk_index, &chunks, &places, &place_ends] {
            w.write(s)?;
        }
        w.finish()?;
        fs::rename(&partial, &self.out)?;
        // So that the new name survives a crash of the machine too.
        if let Some(dir) = self.out.parent().filter(|d| !d.as_os_str().is_empty()) {
            File::open(dir)?.sync_all()?;
        }
        fs::remove_file(temp(&self.out, "dict"))?;
        fs::remove_file(temp(&self.out, "big"))?;
        Ok(())
    }
}
