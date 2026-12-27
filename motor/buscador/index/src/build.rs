//! Builds a segment with a fixed amount of memory: `(gram, doc)` pairs fill a buffer, each full buffer is sorted
//! and appended to a spill file, and its sorted runs are merged in one pass.

use std::collections::{BTreeMap, BinaryHeap};
use std::fs::{self, File};
use std::io::{BufReader, BufWriter, Read, Write};
use std::os::unix::fs::FileExt;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Condvar, Mutex};

use anyhow::{Result, anyhow, ensure};
use find_grams::{Gram, Scratch, doc_grams};
use find_source::{Hash, Source};

use crate::codec::{Run, damaged, get_runs, push_run, put, put_runs};
use crate::definitions::{DEFINITION, Definitions, analyse};
use crate::units::{Cut, chunk_ends, chunk_hash, layout};
use crate::lineage::walk;
use crate::query::Index;
use crate::writer::{DictWriter, temp};

#[derive(Clone, Copy)]
pub struct BuildOptions<'a> {
    /// Threads that read and extract.
    pub threads: usize,
    /// Also index definitions; segments that have them must share the version. Without it they can be added later
    /// with `add_definitions`.
    pub definitions: Option<&'a dyn Definitions>,
    /// Also extract them for the contents that were only in the past. Off: a build does the ones at the tip,
    /// `add` every new one, and `add_definitions` the ones at the tip that lack them.
    pub definitions_history: bool,
    /// Set by another thread to give the work up: it ends with an error and writes nothing.
    pub stop: Option<&'a AtomicBool>,
}

impl Default for BuildOptions<'_> {
    fn default() -> Self {
        BuildOptions { threads: 3, definitions: None, definitions_history: false, stop: None }
    }
}

/// Bytes of the contents being read and extracted at once. A bigger one goes alone.
const IN_FLIGHT: u64 = 4 << 20;
/// Bytes for the sort buffers. Smaller sorts cost no time: the merge takes any number of runs.
const SORT_BYTES: usize = 8 << 20;
/// Over this, the buffers a document grew are given back.
const BIG: u64 = 1 << 20;
/// No content up to this size is cut, so it need not be read to number the units.
const UNCUT: u64 = 128 << 10;

/// The error of work that was told to stop.
#[derive(Debug)]
pub(crate) struct Stopped;

impl std::fmt::Display for Stopped {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("stopped")
    }
}

impl std::error::Error for Stopped {}

pub(crate) fn check_stop(stop: Option<&AtomicBool>) -> Result<()> {
    if stop.is_some_and(|s| s.load(Ordering::Relaxed)) {
        return Err(Stopped.into());
    }
    Ok(())
}

/// Indexes the whole history of `source` into one segment at `out`.
pub fn build(source: &(dyn Source + Sync), out: &Path, opts: BuildOptions) -> Result<()> {
    segment(source, &Index::stack(Vec::new())?, out, opts)
}

/// Writes at `out` the segment that goes on top of `base`: the changes it does not have yet.
pub fn add(source: &(dyn Source + Sync), base: &Index, out: &Path, opts: BuildOptions) -> Result<()> {
    ensure!(!base.segments.is_empty(), "nothing to add to");
    ensure!(source.tip() > base.tip(), "no new changes");
    segment(source, base, out, opts)
}

fn segment(source: &(dyn Source + Sync), base: &Index, out: &Path, opts: BuildOptions) -> Result<()> {
    let definitions = opts.definitions.map_or(0, Definitions::version);
    ensure!(opts.definitions.is_none() || definitions > 0, "the version of an extractor is not zero");
    ensure!(
        opts.definitions.is_none() || base.definitions().is_none_or(|v| v == definitions),
        "the index has definitions of another version: build it again"
    );
    let (mut meta, hashes) = walk(source, base, base.tip() + 1, source.tip(), opts.stop)?;
    let base_docs = meta.base_docs;
    let base_units = base.segments.last().map_or(0, |s| s.base_units + s.nunits);
    let mut spiller = Spiller::new(out, base_docs, base_units, SORT_BYTES);
    let inputs: Vec<Input> = meta
        .docs
        .iter()
        .zip(&hashes)
        .map(|(d, &hash)| Input { hash, size: d.size, path: &meta.paths[d.path as usize], skip: false, define: true })
        .collect();
    let mut inputs = inputs;
    // A first build leaves the past for later; what comes on top of a base is all new.
    if base.segments.is_empty() && !opts.definitions_history {
        inputs.iter_mut().for_each(|i| i.define = false);
        for life in meta.lives.iter().filter(|l| l.to == u32::MAX) {
            inputs[(life.doc - base_docs) as usize].define = true;
        }
    }
    let mut covered: Vec<Run> = Vec::new();
    if definitions != 0 {
        for (i, _) in inputs.iter().enumerate().filter(|(_, input)| input.define) {
            push_run(&mut covered, (base_docs + i as u32, base_docs + i as u32 + 1));
        }
    }
    // Units are numbered before extracting: the big contents are read once more to see where they are cut.
    let big: Vec<usize> = (0..inputs.len()).filter(|&i| inputs[i].size > UNCUT).collect();
    let wanted: Vec<Input> = big.iter().map(|&i| Input { define: false, ..inputs[i] }).collect();
    let mut chunks: Vec<Vec<(u32, u64)>> = meta
        .docs
        .iter()
        .map(|d| vec![(d.size as u32, u64::from_le_bytes(d.hash[..8].try_into().unwrap()))])
        .collect();
    let cut = || -> Task<'_, Vec<(u32, u64)>> {
        Box::new(|_, content| {
            let mut from = 0;
            let ends = chunk_ends(content).into_iter();
            let list = ends.map(|end| (end, chunk_hash(&content[std::mem::replace(&mut from, end as usize)..end as usize])));
            let list: Vec<(u32, u64)> = list.collect();
            Ok(Some(list))
        })
    };
    extract(source, opts.threads.max(1), opts.stop, &wanted, &cut, |i, found| {
        // One chunk keeps the hash of the content.
        if let Some(found) = found.filter(|f| f.len() > 1) {
            chunks[big[i]] = found;
        }
        Ok(true)
    })?;
    drop(wanted);
    let cuts: Vec<Cut> = meta
        .docs
        .iter()
        .zip(chunks)
        .map(|(d, chunks)| Cut {
            parent: (d.parent != u32::MAX && d.parent >= base_docs).then(|| (d.parent - base_docs) as usize),
            root: d.root,
            chunks,
        })
        .collect();
    let (units, unit_ids, starts) = layout(&cuts);
    drop(cuts);
    let mut binary = vec![false; inputs.len()];
    let mut places = vec![Box::<[u8]>::default(); inputs.len()];
    let task = || -> Task<'_, Extracted> {
        let mut scratch = Scratch::default();
        let mut define = opts.definitions.map(Definitions::worker);
        let mut chunk = Vec::new();
        Box::new(move |input, content| {
            let mut out = Extracted::default();
            let mut from = 0;
            for end in chunk_ends(content) {
                let bytes = &content[std::mem::replace(&mut from, end as usize)..end as usize];
                doc_grams(bytes, &mut scratch, &mut chunk);
                out.grams.extend_from_slice(&chunk);
                out.ends.push(out.grams.len());
            }
            if let Some(define) = &mut define
                && input.define
            {
                (out.terms, out.places) = analyse(define, input.path, content)?;
            }
            Ok(Some(out))
        })
    };
    let mut text_bytes = 0;
    extract(source, opts.threads.max(1), opts.stop, &inputs, &task, |i, found| {
        match found {
            Some(found) => {
                text_bytes += inputs[i].size;
                let units = &unit_ids[starts[i]..starts[i + 1]];
                // A content that changed under us would not fit the layout.
                ensure!(found.ends.len() == units.len(), "a content is not what it was");
                let mut from = 0;
                for (&end, &unit) in found.ends.iter().zip(units) {
                    for &g in &found.grams[std::mem::replace(&mut from, end)..end] {
                        spiller.push(g, base_units + unit)?;
                    }
                }
                for &term in &found.terms {
                    spiller.push(term, base_docs + i as u32)?;
                }
                places[i] = found.places;
            }
            None => binary[i] = true,
        }
        Ok(true)
    })?;
    spiller.flush()?;
    drop(inputs);
    for (doc, binary) in meta.docs.iter_mut().zip(binary) {
        doc.binary = binary;
    }
    meta.covered = covered;
    meta.places = places;
    let limit = base_units + units.count;
    (meta.units, meta.base_units, meta.text_bytes) = (units, base_units, text_bytes);

    let mut dict = DictWriter::new(out, base_docs, base_units)?;
    spiller.merge(base_docs + meta.docs.len() as u32, limit, |gram, runs| {
        check_stop(opts.stop)?;
        dict.push(gram, runs)
    })?;
    dict.finish(definitions, &meta)
}

/// The grams of a document, chunk after chunk, and its definitions.
#[derive(Default)]
struct Extracted {
    grams: Vec<Gram>,
    /// Where the grams of each chunk end.
    ends: Vec<usize>,
    terms: Vec<Gram>,
    places: Box<[u8]>,
}

/// What one thread does with a document's bytes. `None` stands for a binary.
pub(crate) type Task<'a, T> = Box<dyn FnMut(&Input<'_>, &[u8]) -> Result<Option<T>> + 'a>;

/// Reads and extracts with several threads, handing the results to `sink` in the order of `inputs` until it
/// returns false. Binaries give `None`.
pub(crate) fn extract<'a, T: Send>(
    source: &(dyn Source + Sync),
    threads: usize,
    stop: Option<&AtomicBool>,
    inputs: &[Input<'_>],
    task: &(dyn Fn() -> Task<'a, T> + Sync),
    mut sink: impl FnMut(usize, Option<T>) -> Result<bool>,
) -> Result<()> {
    struct State<T> {
        next: usize,
        taken: usize,
        /// Sum of the sizes of the contents some thread holds.
        bytes: u64,
        done: BTreeMap<usize, Result<Option<T>>>,
        stop: bool,
    }
    // Documents extracted ahead of the consumer: what bounds their memory.
    let window = threads * 4;
    let state = Mutex::new(State { next: 0, taken: 0, bytes: 0, done: BTreeMap::new(), stop: false });
    let changed = Condvar::new();
    std::thread::scope(|scope| {
        for _ in 0..threads {
            scope.spawn(|| {
                let mut run = task();
                loop {
                    let i = {
                        let mut s = state.lock().unwrap();
                        while !s.stop
                            && s.next < inputs.len()
                            && (s.next >= s.taken + window
                                || (s.bytes > 0 && s.bytes + inputs[s.next].size > IN_FLIGHT))
                        {
                            s = changed.wait(s).unwrap();
                        }
                        if s.stop || s.next >= inputs.len() {
                            return;
                        }
                        s.bytes += inputs[s.next].size;
                        s.next += 1;
                        s.next - 1
                    };
                    let result = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
                        let input = &inputs[i];
                        if input.skip {
                            return Ok(None);
                        }
                        let content = source.read(&input.hash)?;
                        if content.contains(&0) {
                            return Ok(None);
                        }
                        run(input, &content)
                    }))
                    .unwrap_or_else(|_| Err(anyhow!("extraction panicked")));
                    if inputs[i].size > BIG {
                        run = task();
                    }
                    let mut s = state.lock().unwrap();
                    s.bytes -= inputs[i].size;
                    s.done.insert(i, result);
                    drop(s);
                    changed.notify_all();
                }
            });
        }
        let mut consume = || -> Result<()> {
            for i in 0..inputs.len() {
                check_stop(stop)?;
                let result = {
                    let mut s = state.lock().unwrap();
                    loop {
                        if let Some(r) = s.done.remove(&i) {
                            break r;
                        }
                        s = changed.wait(s).unwrap();
                    }
                };
                if !sink(i, result?)? {
                    break;
                }
                state.lock().unwrap().taken = i + 1;
                changed.notify_all();
            }
            Ok(())
        };
        let result = consume();
        state.lock().unwrap().stop = true;
        changed.notify_all();
        result
    })
}

/// What a thread needs to extract one document.
#[derive(Clone, Copy)]
pub(crate) struct Input<'a> {
    pub hash: Hash,
    pub size: u64,
    /// Where the content first appeared.
    pub path: &'a str,
    /// Known to be binary: not even read.
    pub skip: bool,
    /// Gets definitions, if there is an extractor.
    pub define: bool,
}

struct Spiller {
    base_docs: u32,
    base_units: u32,
    /// `gram << 32 | id`: a unit for the grams of the text, a document for definition terms.
    pairs: Vec<u64>,
    scratch: Vec<u64>,
    capacity: usize,
    /// The last id of each of the two kinds, and whether the buffer came in that order.
    last: [u32; 2],
    in_order: bool,
    /// Every sorted run goes to the same file, so any number of them needs one descriptor.
    path: PathBuf,
    file: Option<File>,
    /// `(start, end)` of each run in the file.
    runs: Vec<(u64, u64)>,
}

/// Sorts by gram and then id. When the ids already come in order, a stable sort by gram is enough.
fn radix(pairs: &mut Vec<u64>, scratch: &mut Vec<u64>, in_order: bool) {
    scratch.resize(pairs.len(), 0);
    let shifts: &[u32] = if in_order { &[32, 43, 54] } else { &[0, 11, 22, 32, 43, 54] };
    for &shift in shifts {
        let mut count = [0usize; 2048];
        // The third pass over the id ends where the gram begins.
        let mask = if shift == 22 { 1023 } else { 2047 };
        for &p in pairs.iter() {
            count[(p >> shift) as usize & mask] += 1;
        }
        let mut at = 0;
        for c in &mut count {
            (at, *c) = (at + *c, at);
        }
        for &p in pairs.iter() {
            let c = &mut count[(p >> shift) as usize & mask];
            scratch[*c] = p;
            *c += 1;
        }
        std::mem::swap(pairs, scratch);
    }
}

/// Sorts runs that may come in any order and joins those that touch.
fn coalesce(runs: &mut Vec<Run>) {
    if runs.is_sorted_by(|a, b| a.1 < b.0) {
        return;
    }
    runs.sort_unstable();
    let mut kept = 0;
    for i in 1..runs.len() {
        if runs[i].0 <= runs[kept].1 {
            runs[kept].1 = runs[kept].1.max(runs[i].1);
        } else {
            kept += 1;
            runs[kept] = runs[i];
        }
    }
    runs.truncate(kept + 1);
}

impl Spiller {
    fn new(out: &Path, base_docs: u32, base_units: u32, memory: usize) -> Spiller {
        let capacity = (memory / 16).max(16);
        Spiller {
            base_docs,
            base_units,
            pairs: Vec::with_capacity(capacity),
            scratch: Vec::with_capacity(capacity),
            capacity,
            last: [0; 2],
            in_order: true,
            path: temp(out, "runs"),
            file: None,
            runs: Vec::new(),
        }
    }

    fn push(&mut self, gram: Gram, id: u32) -> Result<()> {
        if self.pairs.len() == self.capacity {
            self.flush()?;
        }
        let last = &mut self.last[usize::from(gram >= DEFINITION)];
        self.in_order &= *last <= id;
        *last = id;
        self.pairs.push(u64::from(gram) << 32 | u64::from(id));
        Ok(())
    }

    fn base(&self, gram: Gram) -> u32 {
        if gram >= DEFINITION { self.base_docs } else { self.base_units }
    }

    /// A run: for each gram, `gram`, posting length, posting.
    fn flush(&mut self) -> Result<()> {
        if self.pairs.is_empty() {
            return Ok(());
        }
        radix(&mut self.pairs, &mut self.scratch, self.in_order);
        (self.in_order, self.last) = (true, [0; 2]);
        if self.file.is_none() {
            self.file = Some(File::options().read(true).write(true).create(true).truncate(true).open(&self.path)?);
        }
        let start = self.runs.last().map_or(0, |r| r.1);
        let mut end = start;
        let mut w = BufWriter::new(self.file.as_ref().unwrap());
        let (mut runs, mut posting, mut head) = (Vec::new(), Vec::new(), Vec::new());
        for group in self.pairs.chunk_by(|a, b| a >> 32 == b >> 32) {
            runs.clear();
            for &p in group {
                push_run(&mut runs, (p as u32, p as u32 + 1));
            }
            posting.clear();
            put_runs(&mut posting, self.base((group[0] >> 32) as u32), &runs);
            head.clear();
            put(&mut head, group[0] >> 32);
            put(&mut head, posting.len() as u64);
            w.write_all(&head)?;
            w.write_all(&posting)?;
            end += (head.len() + posting.len()) as u64;
        }
        w.flush()?;
        drop(w);
        self.runs.push((start, end));
        self.pairs.clear();
        Ok(())
    }

    fn merge(&mut self, docs: u32, units: u32, mut f: impl FnMut(Gram, &[Run]) -> Result<()>) -> Result<()> {
        self.pairs = Vec::new();
        self.scratch = Vec::new();
        let buffer = (self.capacity * 16 / self.runs.len().max(1)).clamp(4 << 10, 64 << 10);
        let mut files = Vec::new();
        if let Some(file) = &self.file {
            for &(at, end) in &self.runs {
                let r = BufReader::with_capacity(buffer, Slice { file, at, end });
                files.push(RunReader { r, posting: Vec::new() });
            }
        }
        // Smallest gram first, then oldest run: that mostly keeps ids in order.
        let mut heap = BinaryHeap::new();
        for (i, file) in files.iter_mut().enumerate() {
            if let Some(g) = file.next()? {
                heap.push(std::cmp::Reverse((g, i)));
            }
        }
        let (mut runs, mut one) = (Vec::new(), Vec::new());
        while let Some(&std::cmp::Reverse((gram, _))) = heap.peek() {
            runs.clear();
            let limit = if gram >= DEFINITION { docs } else { units };
            while let Some(&std::cmp::Reverse((g, i))) = heap.peek()
                && g == gram
            {
                heap.pop();
                one.clear();
                get_runs(&files[i].posting, self.base(gram), limit, &mut one)?;
                runs.extend_from_slice(&one);
                if let Some(next) = files[i].next()? {
                    heap.push(std::cmp::Reverse((next, i)));
                }
            }
            coalesce(&mut runs);
            f(gram, &runs)?;
        }
        Ok(())
    }
}

impl Drop for Spiller {
    fn drop(&mut self) {
        if self.file.is_some() {
            let _ = fs::remove_file(&self.path);
        }
    }
}

/// Part of a file, read without moving its cursor.
struct Slice<'a> {
    file: &'a File,
    at: u64,
    end: u64,
}

impl Read for Slice<'_> {
    fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
        let n = (buf.len() as u64).min(self.end - self.at) as usize;
        let n = self.file.read_at(&mut buf[..n], self.at)?;
        self.at += n as u64;
        Ok(n)
    }
}

struct RunReader<'a> {
    r: BufReader<Slice<'a>>,
    posting: Vec<u8>,
}

impl RunReader<'_> {
    fn varint(&mut self) -> Result<Option<u64>> {
        let (mut v, mut shift) = (0u64, 0);
        loop {
            let mut b = [0];
            if self.r.read(&mut b)? == 0 {
                ensure!(shift == 0, damaged());
                return Ok(None);
            }
            v |= u64::from(b[0] & 0x7f) << shift;
            if b[0] < 0x80 {
                return Ok(Some(v));
            }
            shift += 7;
            ensure!(shift < 64, damaged());
        }
    }

    fn next(&mut self) -> Result<Option<Gram>> {
        let Some(gram) = self.varint()? else { return Ok(None) };
        let len = self.varint()?.ok_or_else(damaged)?;
        self.posting.resize(usize::try_from(len)?, 0);
        self.r.read_exact(&mut self.posting)?;
        Ok(Some(u32::try_from(gram)?))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// What a build of many sorted runs gives must be what one gives: the test data of the others fits in one.
    #[test]
    fn any_number_of_sorted_runs_merges_the_same() -> Result<()> {
        let out = std::env::temp_dir().join(format!("find-index-test-{}-spill", std::process::id()));
        let merged = |memory: usize| -> Result<(usize, Vec<(Gram, Vec<Run>)>)> {
            let mut spiller = Spiller::new(&out, 5, 10, memory);
            // Text grams on units and definition terms on documents, ids out of order here and there.
            for i in 0..3000u32 {
                let unit = 10 + (i * 7 % 100) / 3 + i / 100;
                spiller.push(i * 31 % 50, unit)?;
                spiller.push(DEFINITION | (i % 9), 5 + i / 200)?;
            }
            spiller.flush()?;
            let runs = spiller.runs.len();
            let mut found = Vec::new();
            spiller.merge(100, 100, |gram, list| {
                found.push((gram, list.to_vec()));
                Ok(())
            })?;
            Ok((runs, found))
        };
        let (one, whole) = merged(1 << 20)?;
        let (many, pieces) = merged(16 * 64)?;
        assert!(one == 1 && many > 50, "{one} {many}");
        assert_eq!(whole.len(), 59);
        assert_eq!(whole, pieces);
        Ok(())
    }
}
