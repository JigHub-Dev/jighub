//! A read-only reader of jig's packs (`JIGPACK2` or `JIGPACK1`, with their `JIGPIDX1` index) and
//! loose blobs, made for reading many contents from many threads: the packs are mapped, nothing is
//! locked, and each thread brings its own decompressor, buffers and cache of delta bases
//! ([`ReaderScratch`]).
//!
//! Lengths and ranges are always checked: a damaged pack is an error, never a panic or a read out of
//! bounds. jig checks every content before it publishes a pack, so packed contents are not hashed
//! again; loose ones are. A pack must not be truncated while it is mapped: jig never rewrites one,
//! it only adds and removes them, and a removed one stays readable through its mapping. With many
//! threads glibc keeps what they freed in one arena each: a server does well to run with
//! `MALLOC_ARENA_MAX=2`, which cost no time in the measures.

use std::collections::{HashMap, HashSet, VecDeque};
use std::fs::File;
use std::io::{ErrorKind, Read};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::OsStringExt;
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, OnceLock};

use anyhow::{Context, Result, bail, ensure};

use crate::Hash;

const PACK_MAGIC: &[u8; 8] = b"JIGPACK2";
const PACK_MAGIC_V1: &[u8; 8] = b"JIGPACK1";
const IDX_MAGIC: &[u8; 8] = b"JIGPIDX1";
const IDX_HEADER: usize = 56;
const IDX_ENTRY: usize = 97;
const IDX_SUM: usize = 32;
const KIND_DELTA: u8 = 1;
const KIND_ZSTD: u8 = 2;
const KIND_MANIFEST: u8 = 4;
/// jig keeps nothing bigger than this compressed.
const MAX_COMPRESSED: u64 = 64 << 20;
/// jig writes chains of 50; this only stops a loop.
const MAX_CHAIN: usize = 300;
/// Bytes of delta bases a thread keeps. More made no read measured faster.
pub const DEFAULT_BASE_CACHE: usize = 1 << 20;

/// A buffer that grew past this is given back instead of being kept for the next read.
const KEEP: usize = 1 << 20;

/// Records closer than this are asked for in one go: at most the rest of a page lies between.
const GAP: usize = 4 << 10;
/// The system reads no more than its readahead of each request, 128 KB by default.
const REQUEST: usize = 128 << 10;
/// Contents looked at to tell whether a set of contents is in memory already.
const SAMPLE: usize = 8;

fn page_size() -> usize {
    static SIZE: OnceLock<usize> = OnceLock::new();
    // SAFETY: asks for a constant of the system.
    *SIZE.get_or_init(|| usize::try_from(unsafe { libc::sysconf(libc::_SC_PAGESIZE) }).unwrap_or(4096))
}

/// A whole file mapped read only.
#[derive(Debug)]
struct Map {
    ptr: *mut libc::c_void,
    len: usize,
}

// SAFETY: the mapping is private, read only and lives as long as the value.
unsafe impl Send for Map {}
// SAFETY: as above; nobody writes through it.
unsafe impl Sync for Map {}

impl Map {
    fn open(file: &File) -> Result<Map> {
        let len = usize::try_from(file.metadata()?.len())?;
        ensure!(len > 0, "empty file");
        // SAFETY: a new mapping of an open file, of its length.
        let ptr = unsafe { libc::mmap(std::ptr::null_mut(), len, libc::PROT_READ, libc::MAP_PRIVATE, file.as_raw_fd(), 0) };
        ensure!(ptr != libc::MAP_FAILED, "mmap: {}", std::io::Error::last_os_error());
        Ok(Map { ptr, len })
    }

    fn bytes(&self) -> &[u8] {
        // SAFETY: `ptr` maps `len` readable bytes until drop.
        unsafe { std::slice::from_raw_parts(self.ptr.cast(), self.len) }
    }

    /// Asks the system to start reading `from..to`, without waiting for it.
    fn want(&self, from: usize, to: usize) {
        let to = to.min(self.len);
        let mut at = from - from % page_size();
        while at < to {
            let len = REQUEST.min(to - at);
            // SAFETY: the range is within the mapping and starts on a page; the advice changes no byte. It is
            // only a hint, so a failure is of no account.
            unsafe { libc::madvise(self.ptr.byte_add(at), len, libc::MADV_WILLNEED) };
            at += len;
        }
    }

    /// Whether the page of `at` is in memory.
    fn holds(&self, at: usize) -> bool {
        if at >= self.len {
            return false;
        }
        let mut state = [0u8; 1];
        // SAFETY: one page of the mapping, from its start, and a byte of room for the one page.
        let done = unsafe {
            libc::mincore(self.ptr.byte_add(at - at % page_size()), 1, state.as_mut_ptr().cast())
        };
        done == 0 && state[0] & 1 != 0
    }
}

impl Drop for Map {
    fn drop(&mut self) {
        // SAFETY: the mapping made in `open`, unmapped once.
        unsafe { libc::munmap(self.ptr, self.len) };
    }
}

fn u64_at(bytes: &[u8], at: usize) -> u64 {
    u64::from_le_bytes(std::array::from_fn(|i| bytes[at + i]))
}

#[derive(Debug, Clone, Copy)]
struct Entry {
    offset: u64,
    size: u64,
    stored: u64,
    depth: u8,
    base: Hash,
}

#[derive(Debug)]
struct Pack {
    /// Unique in the process: what keys its cached bases.
    id: u64,
    pack: Map,
    idx: Map,
    bits: u32,
    /// The first entry of each hash prefix, and `count` at the end.
    fan: Vec<u32>,
    v1: bool,
}

impl Pack {
    fn open(idx_path: &Path) -> Result<Pack> {
        static IDS: AtomicU64 = AtomicU64::new(0);
        let idx = Map::open(&File::open(idx_path)?)?;
        let raw = idx.bytes();
        ensure!(raw.len() >= IDX_HEADER + IDX_SUM && &raw[..8] == IDX_MAGIC, "not a pack index");
        let pack_len = u64_at(raw, 8);
        let count = usize::try_from(u64_at(raw, 48))?;
        ensure!(
            count <= u32::MAX as usize && count.checked_mul(IDX_ENTRY) == Some(raw.len() - IDX_HEADER - IDX_SUM),
            "the index has a wrong length"
        );
        let body = raw.len() - IDX_SUM;
        ensure!(blake3::hash(&raw[..body]).as_bytes() == &raw[body..], "the checksum of the index does not match");

        let bits = (count as u64 / 32).next_power_of_two().trailing_zeros().clamp(8, 20);
        let mut fan = vec![0u32; (1 << bits) + 1];
        let mut last: &[u8] = &[0; 32];
        for entry in raw[IDX_HEADER..body].chunks_exact(IDX_ENTRY) {
            ensure!(&entry[..32] >= last, "the index is out of order");
            last = &entry[..32];
            fan[prefix(entry, bits) + 1] += 1;
        }
        for i in 1..fan.len() {
            fan[i] += fan[i - 1];
        }

        let pack = Map::open(&File::open(idx_path.with_extension("pack"))?)?;
        let magic = pack.bytes().get(..8).context("the pack is too short")?;
        let v1 = magic == PACK_MAGIC_V1;
        ensure!((v1 || magic == PACK_MAGIC) && pack.len as u64 == pack_len, "the pack does not match its index");
        let id = IDS.fetch_add(1, Ordering::Relaxed);
        Ok(Pack { id, pack, idx, bits, fan, v1 })
    }

    fn raw_entry(&self, i: usize) -> &[u8] {
        &self.idx.bytes()[IDX_HEADER + i * IDX_ENTRY..][..IDX_ENTRY]
    }

    fn find(&self, hash: &Hash) -> Result<Option<Entry>> {
        let p = prefix(hash, self.bits);
        let (mut lo, mut hi) = (self.fan[p] as usize, self.fan[p + 1] as usize);
        while lo < hi {
            let mid = (lo + hi) / 2;
            let raw = self.raw_entry(mid);
            match raw[..32].cmp(&hash[..]) {
                std::cmp::Ordering::Less => lo = mid + 1,
                std::cmp::Ordering::Greater => hi = mid,
                std::cmp::Ordering::Equal => {
                    let entry = Entry {
                        offset: u64_at(raw, 32),
                        size: u64_at(raw, 40),
                        stored: u64_at(raw, 48),
                        depth: raw[64],
                        base: std::array::from_fn(|i| raw[65 + i]),
                    };
                    ensure!(entry.offset >= 8 && entry.offset < self.pack.len as u64, "an entry points outside the pack");
                    return Ok(Some(entry));
                }
            }
        }
        Ok(None)
    }

    /// The bytes of the record of `entry` in the pack.
    fn span(&self, entry: &Entry) -> (usize, usize) {
        let header: u64 = if entry.depth > 0 { 49 } else { 17 };
        let end = entry.offset.saturating_add(header).saturating_add(entry.stored).min(self.pack.len as u64);
        (entry.offset as usize, end as usize)
    }

    /// The first byte of the record of `entry`.
    fn kind(&self, entry: &Entry) -> u8 {
        self.pack.bytes()[entry.offset as usize]
    }

    /// The kind and payload of a record, its header checked against the index.
    fn record(&self, entry: &Entry) -> Result<(u8, &[u8])> {
        let header: u64 = if entry.depth > 0 { 49 } else { 17 };
        let end = header
            .checked_add(entry.stored)
            .and_then(|len| entry.offset.checked_add(len))
            .filter(|&end| end <= self.pack.len as u64)
            .context("a record ends outside its pack")?;
        let record = &self.pack.bytes()[entry.offset as usize..end as usize];
        let kind = record[0];
        let known = if self.v1 { KIND_DELTA } else { KIND_DELTA | KIND_ZSTD | KIND_MANIFEST };
        ensure!(
            kind & !known == 0
                && (kind & KIND_DELTA != 0) == (entry.depth > 0)
                && u64_at(record, 1) == entry.size
                && u64_at(record, 9) == entry.stored
                && (entry.depth == 0 || record[17..49] == entry.base),
            "the record at {} does not match its index",
            entry.offset
        );
        Ok((kind, &record[header as usize..]))
    }
}

fn prefix(hash: &[u8], bits: u32) -> usize {
    (u32::from_be_bytes(std::array::from_fn(|i| hash[i])) >> (32 - bits)) as usize
}

/// A content of a pack: which pack and where.
type Place = (usize, Entry);

/// What one thread needs to read: decompressor, buffers and recently used delta bases.
pub struct ReaderScratch {
    zstd: Option<zstd::bulk::Decompressor<'static>>,
    cache: Bases,
    delta: Vec<u8>,
    built: Vec<u8>,
    next: Vec<u8>,
}

impl Default for ReaderScratch {
    fn default() -> ReaderScratch {
        ReaderScratch::with_base_cache(DEFAULT_BASE_CACHE)
    }
}

impl std::fmt::Debug for ReaderScratch {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("ReaderScratch").field("cached", &self.cache.bytes).finish_non_exhaustive()
    }
}

impl ReaderScratch {
    fn release_big_buffers(&mut self) {
        for buffer in [&mut self.delta, &mut self.built, &mut self.next] {
            if buffer.capacity() > KEEP {
                *buffer = Vec::new();
            }
        }
    }

    /// A scratch that keeps at most `bytes` of delta bases.
    pub fn with_base_cache(bytes: usize) -> ReaderScratch {
        ReaderScratch {
            zstd: None,
            cache: Bases { cap: bytes, ..Bases::default() },
            delta: Vec::new(),
            built: Vec::new(),
            next: Vec::new(),
        }
    }
}

/// Pack and offset.
type Key = (u64, u64);

/// Oldest out first, up to a fixed number of bytes.
#[derive(Default)]
struct Bases {
    map: HashMap<Key, Box<[u8]>>,
    order: VecDeque<Key>,
    bytes: usize,
    cap: usize,
}

impl Bases {
    fn put(&mut self, key: Key, content: &[u8]) {
        if content.len() > self.cap / 4 || self.map.contains_key(&key) {
            return;
        }
        while self.bytes + content.len() > self.cap {
            let Some(old) = self.order.pop_front() else { break };
            self.bytes -= self.map.remove(&old).map_or(0, |c| c.len());
        }
        self.bytes += content.len();
        self.order.push_back(key);
        self.map.insert(key, content.into());
    }
}

/// The packs and loose blobs of a project. The packs are those listed when it was opened.
#[derive(Debug)]
pub struct PackReader {
    /// The `blobs` folder.
    root: PathBuf,
    /// The indexes found, sorted, whether or not their pack could be opened.
    listed: Vec<PathBuf>,
    /// Sorted by name; a content in several is read from the last, as jig does.
    packs: Vec<(PathBuf, Arc<Pack>)>,
}

fn list(blobs: &Path) -> Result<Vec<PathBuf>> {
    let mut names = Vec::new();
    match std::fs::read_dir(blobs.join("packs")) {
        Ok(items) => {
            for item in items {
                let path = item?.path();
                if path.extension().is_some_and(|e| e == "idx") {
                    names.push(path);
                }
            }
        }
        Err(e) if e.kind() == ErrorKind::NotFound => {}
        Err(e) => return Err(e.into()),
    }
    names.sort();
    Ok(names)
}

impl PackReader {
    /// Maps the packs of the `blobs` folder of a project. A pack that is gone by now or does not
    /// match its index is left out: whoever reads asks jig for what is not found here.
    pub fn open(blobs: &Path) -> Result<PackReader> {
        Ok(Self::load(blobs.to_path_buf(), list(blobs)?, &[]))
    }

    /// A reader of the packs there are now, if the list changed since this one was made. The packs
    /// both have are not opened again.
    pub(crate) fn reopened(&self) -> Result<Option<PackReader>> {
        let listed = list(&self.root)?;
        Ok((listed != self.listed).then(|| Self::load(self.root.clone(), listed, &self.packs)))
    }

    fn load(root: PathBuf, mut listed: Vec<PathBuf>, open: &[(PathBuf, Arc<Pack>)]) -> PackReader {
        let mut packs = Vec::with_capacity(listed.len());
        listed.retain(|path| {
            if let Some(kept) = open.iter().find(|(p, _)| p == path) {
                packs.push(kept.clone());
                return true;
            }
            match Pack::open(path) {
                Ok(pack) => packs.push((path.clone(), Arc::new(pack))),
                // Removed after it was listed: not remembered, so that the next look sees it.
                Err(e) if e.downcast_ref::<std::io::Error>().is_some_and(|e| e.kind() == ErrorKind::NotFound) => {
                    return false;
                }
                Err(_) => {}
            }
            true
        });
        PackReader { root, listed, packs }
    }

    fn find(&self, hash: &Hash) -> Result<Option<Place>> {
        for (i, (_, pack)) in self.packs.iter().enumerate().rev() {
            if let Some(entry) = pack.find(hash)? {
                return Ok(Some((i, entry)));
            }
        }
        Ok(None)
    }

    /// Asks the system to start reading what these contents take from disk, in the order it is there: their records
    /// and those of the bases of their deltas, and their loose files. It does not wait for that, and does nothing
    /// if what it samples is in memory already. What cannot be found is left for the read to tell.
    pub fn prefetch<'a>(&self, hashes: impl Iterator<Item = &'a Hash>) {
        let places: Vec<_> = hashes.map(|hash| (hash, self.find(hash).ok().flatten())).collect();
        let step = places.len().div_ceil(SAMPLE).max(1);
        let in_memory = |(hash, place): &(&Hash, Option<Place>)| match place {
            Some(p) => self.packs[p.0].1.pack.holds(p.1.offset as usize),
            None => self.loose_in_memory(hash),
        };
        if places.iter().step_by(step).all(in_memory) {
            return;
        }
        let mut spans: Vec<(usize, usize, usize)> = Vec::new();
        let mut seen = HashSet::new();
        for (hash, place) in places {
            let Some(mut at) = place else {
                self.prefetch_loose(hash);
                continue;
            };
            // A base that was walked before has its own bases already listed.
            while seen.insert((at.0, at.1.offset)) {
                let (from, to) = self.packs[at.0].1.span(&at.1);
                spans.push((at.0, from, to));
                let base = if at.1.depth > 0 { self.find(&at.1.base).ok().flatten() } else { None };
                let Some(base) = base else { break };
                at = base;
            }
        }
        spans.sort_unstable();
        let mut spans = spans.into_iter();
        let Some(mut run) = spans.next() else { return };
        for (pack, from, to) in spans {
            if pack == run.0 && from <= run.2 + GAP {
                run.2 = run.2.max(to);
            } else {
                self.packs[run.0].1.pack.want(run.1, run.2);
                run = (pack, from, to);
            }
        }
        self.packs[run.0].1.pack.want(run.1, run.2);
    }

    #[cfg(target_os = "linux")]
    fn prefetch_loose(&self, hash: &Hash) {
        if let Ok(file) = self.open_loose(hash) {
            // SAFETY: an open file; the advice changes no byte and is only a hint.
            unsafe { libc::posix_fadvise(file.as_raw_fd(), 0, 0, libc::POSIX_FADV_WILLNEED) };
        }
    }

    #[cfg(not(target_os = "linux"))]
    fn prefetch_loose(&self, _: &Hash) {}

    /// Whether the start of a loose file is in memory; also if there is no file, as there is nothing to ask for.
    #[cfg(target_os = "linux")]
    fn loose_in_memory(&self, hash: &Hash) -> bool {
        let Ok(file) = self.open_loose(hash) else { return true };
        let mut byte = 0u8;
        let into = libc::iovec { iov_base: (&raw mut byte).cast(), iov_len: 1 };
        // SAFETY: an open file and one buffer of one byte, which outlives the call.
        unsafe { libc::preadv2(file.as_raw_fd(), &into, 1, 0, libc::RWF_NOWAIT) != -1 }
    }

    #[cfg(not(target_os = "linux"))]
    fn loose_in_memory(&self, _: &Hash) -> bool {
        true
    }

    /// Reads a content into `out`, which is given back first if an earlier, bigger content left it
    /// much larger than this one needs; nothing else big is kept after the read. `false` if this
    /// reader does not have it (absent, packed since it was opened, a loose file that is not what
    /// its name says, or a manifest record, which jig has to rebuild).
    pub fn read_into(&self, hash: &Hash, out: &mut Vec<u8>, scratch: &mut ReaderScratch) -> Result<bool> {
        out.clear();
        let Some(place) = self.find(hash)? else {
            return self.loose(hash, out);
        };
        if self.packs[place.0].1.kind(&place.1) & KIND_MANIFEST != 0 {
            return Ok(false);
        }
        fit(out, usize::try_from(place.1.size)?.min(MAX_COMPRESSED as usize));
        let read = self.unpack(place, out, scratch);
        scratch.release_big_buffers();
        read?;
        Ok(true)
    }

    fn open_loose(&self, hash: &Hash) -> std::io::Result<File> {
        const HEX: &[u8; 16] = b"0123456789abcdef";
        let mut name = Vec::with_capacity(65);
        for (i, byte) in hash.iter().enumerate() {
            name.extend([HEX[usize::from(byte >> 4)], HEX[usize::from(byte & 15)]]);
            if i == 0 {
                name.push(b'/');
            }
        }
        let path = self.root.join(std::ffi::OsString::from_vec(name));
        File::options().read(true).custom_flags(libc::O_NOFOLLOW).open(path)
    }

    fn loose(&self, hash: &Hash, out: &mut Vec<u8>) -> Result<bool> {
        match self.open_loose(hash) {
            Ok(mut file) => {
                fit(out, usize::try_from(file.metadata()?.len())?);
                file.read_to_end(out)?;
                Ok(blake3::hash(out).as_bytes() == hash)
            }
            Err(e) if e.kind() == ErrorKind::NotFound => Ok(false),
            Err(e) => Err(e.into()),
        }
    }

    /// Rebuilds a packed content into `out`, following its chain of deltas down to a whole content
    /// or a base already at hand.
    fn unpack(&self, place: Place, out: &mut Vec<u8>, scratch: &mut ReaderScratch) -> Result<()> {
        let key = |p: &Place| (self.packs[p.0].1.id, p.1.offset);
        if let Some(hit) = scratch.cache.map.get(&key(&place)) {
            out.extend_from_slice(hit);
            return Ok(());
        }
        if place.1.depth == 0 {
            return self.payload(&place, out, scratch);
        }

        let mut chain = vec![place];
        let mut at = place;
        let cached = loop {
            ensure!(chain.len() <= MAX_CHAIN, "a chain of deltas is too long");
            at = self.find(&at.1.base)?.context("the base of a delta is not in any pack")?;
            if scratch.cache.map.contains_key(&key(&at)) {
                break true;
            }
            if at.1.depth == 0 {
                break false;
            }
            chain.push(at);
        };

        // The buffers leave the scratch while it is borrowed to decompress; on error they are lost,
        // which only costs the next read an allocation.
        let mut base = std::mem::take(&mut scratch.built);
        let mut next = std::mem::take(&mut scratch.next);
        let mut delta = std::mem::take(&mut scratch.delta);
        base.clear();
        if cached {
            base.extend_from_slice(&scratch.cache.map[&key(&at)]);
        } else {
            ensure!(self.packs[at.0].1.kind(&at.1) & KIND_MANIFEST == 0, "a delta against a manifest record");
            self.payload(&at, &mut base, scratch)?;
            scratch.cache.put(key(&at), &base);
        }
        for (i, place) in chain.iter().enumerate().rev() {
            delta.clear();
            self.payload(place, &mut delta, scratch)?;
            // The last one is built where it is wanted: one buffer less of a big file.
            if i == 0 {
                apply(&base, &delta, place.1.size, out)?;
                scratch.cache.put(key(place), out);
            } else {
                apply(&base, &delta, place.1.size, &mut next)?;
                std::mem::swap(&mut base, &mut next);
                scratch.cache.put(key(place), &base);
            }
        }
        (scratch.built, scratch.next, scratch.delta) = (base, next, delta);
        Ok(())
    }

    /// The payload of one record, decompressed, appended to the empty `out`: the content, or the
    /// delta.
    fn payload(&self, place: &Place, out: &mut Vec<u8>, scratch: &mut ReaderScratch) -> Result<()> {
        let (pack, entry) = (&self.packs[place.0].1, &place.1);
        let (kind, payload) = pack.record(entry)?;
        if kind & KIND_ZSTD == 0 {
            out.extend_from_slice(payload);
        } else {
            ensure!(entry.size <= MAX_COMPRESSED, "a compressed record announces {} bytes", entry.size);
            // A compressed delta is at most half of its content, as jig encodes it.
            let cap = if entry.depth > 0 { entry.size / 2 } else { entry.size } as usize;
            out.reserve(cap);
            let zstd = match &mut scratch.zstd {
                Some(zstd) => zstd,
                slot => slot.insert(zstd::bulk::Decompressor::new()?),
            };
            zstd.decompress_to_buffer(payload, out).context("a compressed record cannot be read")?;
        }
        ensure!(entry.depth > 0 || out.len() as u64 == entry.size, "a content has a wrong length");
        Ok(())
    }
}

/// Gets the empty `out` ready for `size` bytes, without keeping a much bigger allocation.
fn fit(out: &mut Vec<u8>, size: usize) {
    // Also before growing: a reallocation would hold the old content and the new room at once.
    if out.capacity() < size || (out.capacity() > KEEP && out.capacity() / 2 > size) {
        *out = Vec::new();
    }
    out.reserve_exact(size);
}

fn varint(bytes: &mut &[u8]) -> Result<u64> {
    let mut value = 0;
    for shift in (0..64).step_by(7) {
        let (&byte, rest) = bytes.split_first().context("a delta ends early")?;
        *bytes = rest;
        value |= u64::from(byte & 0x7f) << shift;
        if byte < 0x80 {
            return Ok(value);
        }
    }
    bail!("a delta holds a number too long")
}

/// Applies a jig delta (`varint base, varint result`, then inserts `0` and copies `1`).
fn apply(base: &[u8], mut delta: &[u8], size: u64, out: &mut Vec<u8>) -> Result<()> {
    ensure!(varint(&mut delta)? == base.len() as u64, "a delta made for another base");
    ensure!(varint(&mut delta)? == size, "a delta does not build what its index says");
    let size = usize::try_from(size)?;
    out.clear();
    out.reserve(size.min(MAX_COMPRESSED as usize));
    while let Some((&op, rest)) = delta.split_first() {
        delta = rest;
        let piece = match op {
            0 => {
                let len = usize::try_from(varint(&mut delta)?)?;
                let (piece, rest) = delta.split_at_checked(len).context("a literal past the end of its delta")?;
                delta = rest;
                piece
            }
            1 => {
                let from = usize::try_from(varint(&mut delta)?)?;
                let len = usize::try_from(varint(&mut delta)?)?;
                from.checked_add(len)
                    .and_then(|end| base.get(from..end))
                    .context("a copy past the end of the base")?
            }
            _ => bail!("a delta with an unknown operation"),
        };
        ensure!(piece.len() <= size - out.len(), "a delta builds more than it announces");
        out.extend_from_slice(piece);
    }
    ensure!(out.len() == size, "a delta builds less than it announces");
    Ok(())
}
