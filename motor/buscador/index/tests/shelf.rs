//! A project's index in its directory: it follows the history, survives being stopped and never answers for
//! something else.

use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};

use anyhow::{Result, anyhow, ensure};
use find_grams::{Plan, Scratch, doc_grams};
use find_index::{BuildOptions, Damaged, Definitions, Identity, Index, Shelf, State, Worker};
use find_source::{ChangeInfo, FileChange, Hash, Source};

/// Change `n` rewrites one of a few files, or adds one, with words of its own.
#[derive(Clone)]
struct History {
    changes: Vec<Vec<FileChange>>,
    contents: HashMap<Hash, Vec<u8>>,
    states: Vec<BTreeMap<String, Hash>>,
    /// Sets the flag after this many reads.
    stop_after: Option<(usize, std::sync::Arc<AtomicBool>)>,
    reads: std::sync::Arc<AtomicUsize>,
}

impl History {
    fn new(seed: u32, changes: u32) -> History {
        let mut h = History {
            changes: Vec::new(),
            contents: HashMap::new(),
            states: Vec::new(),
            stop_after: None,
            reads: Default::default(),
        };
        let mut state: BTreeMap<String, Hash> = BTreeMap::new();
        for n in 0..changes {
            // The first change brings a lot, so that the first segment is much bigger than what follows.
            let files = if n == 0 { 40 } else { 1 };
            let mut list = Vec::new();
            for i in 0..files {
                let k = (n * 7 + seed + i) % 50;
                let path = format!("f{k}.txt");
                let lines = if n == 0 { 200 } else { 3 };
                let line = |j: u32| format!("w{:x} shared\n", (seed + n * 1009 + i * 131 + j).wrapping_mul(2654435761));
                let text = (0..lines).map(line).collect::<String>().into_bytes();
                let hash: Hash = *blake3::hash(&text).as_bytes();
                let to = Some((hash, text.len() as u64));
                h.contents.insert(hash, text);
                list.push(FileChange { from: state.insert(path.clone(), hash), path, to });
            }
            h.changes.push(list);
            h.states.push(state.clone());
        }
        h
    }

    /// The history up to change `tip`.
    fn until(&self, tip: usize) -> History {
        let mut h = self.clone();
        h.changes.truncate(tip);
        h.states.truncate(tip);
        h
    }
}

impl Source for History {
    fn tip(&self) -> u32 {
        self.changes.len() as u32
    }
    fn changes(&self, from: u32, to: u32, f: &mut dyn FnMut(&ChangeInfo, &[FileChange]) -> Result<()>) -> Result<()> {
        for id in from..=to {
            f(&self.change(id)?, &self.changes[id as usize - 1])?;
        }
        Ok(())
    }
    fn change(&self, id: u32) -> Result<ChangeInfo> {
        Ok(ChangeInfo { id, motive: String::new(), agent: String::new(), task: String::new(), time_ms: 0 })
    }
    fn read(&self, hash: &Hash) -> Result<Vec<u8>> {
        if let Some((after, stop)) = &self.stop_after
            && self.reads.fetch_add(1, Ordering::SeqCst) >= *after
        {
            stop.store(true, Ordering::SeqCst);
        }
        self.contents.get(hash).cloned().ok_or_else(|| anyhow!("no content"))
    }
    fn files(&self, at: u32) -> Result<Vec<(String, Hash, u64)>> {
        let state = &self.states[at as usize - 1];
        Ok(state.iter().map(|(p, h)| (p.clone(), *h, self.contents[h].len() as u64)).collect())
    }
    fn fingerprint(&self, at: u32) -> Result<Hash> {
        ensure!(at >= 1 && at as usize <= self.changes.len(), "no change {at}");
        let record = format!("{:?}", &self.changes[..at as usize]);
        Ok(*blake3::hash(record.as_bytes()).as_bytes())
    }
}

const OPTS: BuildOptions<'static> =
    BuildOptions { threads: 3, definitions: None, definitions_history: false, stop: None };

fn me() -> Identity {
    Identity { id: "p".into(), created_ms: 1 }
}

fn folder(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("find-index-test-{}-shelf-{name}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    dir
}

fn update(dir: &Path, history: &History) -> Result<()> {
    ensure!(Shelf::update(dir, history, &me(), OPTS, &AtomicBool::new(false))?, "stopped");
    Ok(())
}

fn ready(dir: &Path, history: &History) -> Result<Index> {
    match Shelf::open(dir, &me(), history)? {
        State::Ready(index) => Ok(index),
        State::Missing => Err(anyhow!("missing")),
        State::Stale => Err(anyhow!("stale")),
    }
}

fn stale(dir: &Path, identity: &Identity, history: &History) -> Result<bool> {
    Ok(matches!(Shelf::open(dir, identity, history)?, State::Stale))
}

/// Every trigram of some contents finds at each change exactly the files of the history that have it.
fn check(index: &Index, history: &History) -> Result<()> {
    let mut scratch = Scratch::default();
    let mut grams_of = |content: &[u8]| {
        let mut out = Vec::new();
        doc_grams(content, &mut scratch, &mut out);
        out
    };
    let sets: HashMap<Hash, BTreeSet<u32>> =
        history.contents.iter().map(|(h, c)| (*h, grams_of(c).into_iter().collect())).collect();
    let tip = index.tip();
    let pool: Vec<u32> = sets.values().flatten().copied().collect::<BTreeSet<_>>().into_iter().step_by(97).collect();
    for (n, &gram) in pool.iter().enumerate() {
        let at = if n % 2 == 0 { tip } else { 1 + n as u32 % tip };
        let want: BTreeSet<Hash> =
            history.states[at as usize - 1].values().filter(|h| sets[*h].contains(&gram)).copied().collect();
        let mut got = BTreeSet::new();
        if let Some(hits) = index.matching_iter(&Plan::Gram(gram), Some(at), true, None)? {
            for hit in hits {
                got.insert(index.hash(hit?.doc)?);
            }
        } else {
            got = history.states[at as usize - 1].values().copied().collect();
        }
        // Exact when every posting is read.
        ensure!(got == want, "gram {gram} at {at}: {} found, {} there", got.len(), want.len());
    }
    // The paths, change by change.
    for (path, hash) in &history.states[tip as usize - 1] {
        let doc = index.find(hash)?.ok_or_else(|| anyhow!("no document"))?;
        let since = index.last_change(doc, path, tip)?.ok_or_else(|| anyhow!("no life"))?;
        ensure!(history.states[since as usize - 1].get(path) == Some(hash));
        ensure!(since == 1 || history.states[since as usize - 2].get(path) != Some(hash), "arrived later than that");
    }
    Ok(())
}

fn segments(dir: &Path) -> Result<Vec<String>> {
    let current: serde_json::Value = serde_json::from_slice(&std::fs::read(dir.join("CURRENT"))?)?;
    Ok(current["segments"].as_array().unwrap().iter().map(|s| s.as_str().unwrap().to_owned()).collect())
}

fn files(dir: &Path) -> Result<BTreeSet<String>> {
    std::fs::read_dir(dir)?.map(|e| Ok(e?.file_name().to_string_lossy().into_owned())).collect()
}

#[test]
fn one_change_at_a_time_is_the_same_as_at_once() -> Result<()> {
    let dir = folder("steps");
    let history = History::new(3, 60);
    update(&dir, &history.until(20))?;
    let base = segments(&dir)?;
    update(&dir, &history.until(21))?;
    assert_eq!(segments(&dir)?[0], base[0], "a small change rewrote the big segment");
    let mut most = 0;
    for tip in 22..=60 {
        update(&dir, &history.until(tip))?;
        let now = segments(&dir)?;
        assert!(now.len() <= 6, "{now:?}");
        most = most.max(now.len());
        // Nothing but what is in use.
        let mut used: BTreeSet<String> = now.into_iter().collect();
        used.insert("CURRENT".into());
        assert_eq!(files(&dir)?, used);
    }
    assert!(most > 1);
    let once = folder("once");
    update(&once, &history)?;
    check(&ready(&dir, &history)?, &history)?;
    check(&ready(&once, &history)?, &history)?;
    Ok(())
}

#[test]
fn another_project_or_history_is_stale() -> Result<()> {
    let dir = folder("stale");
    let history = History::new(5, 30);
    assert!(matches!(Shelf::open(&dir, &me(), &history)?, State::Missing));
    update(&dir, &history)?;
    for other in [Identity { id: "q".into(), ..me() }, Identity { created_ms: 2, ..me() }] {
        assert!(stale(&dir, &other, &history)?);
    }
    // The same number of changes, another history.
    let replaced = History::new(6, 30);
    assert!(stale(&dir, &me(), &replaced)?);
    assert!(stale(&dir, &me(), &history.until(29))?, "the source went back");
    update(&dir, &replaced)?;
    check(&ready(&dir, &replaced)?, &replaced)?;
    // Behind the source is still ready.
    assert_eq!(ready(&dir, &History::new(6, 40))?.tip(), 30);
    Ok(())
}

/// What the index answers to some trigrams, and where their files are.
fn answers(index: &Index, history: &History) -> Result<Vec<(Vec<Hash>, Vec<u32>)>> {
    let mut scratch = Scratch::default();
    let mut grams = Vec::new();
    doc_grams(&history.contents[&history.states[0]["f8.txt"]], &mut scratch, &mut grams);
    let mut out = Vec::new();
    for &gram in grams.iter().step_by(41) {
        let (mut hashes, mut since) = (Vec::new(), Vec::new());
        for hit in index.matching_iter(&Plan::Gram(gram), None, true, None)?.into_iter().flatten() {
            let doc = hit?.doc;
            hashes.push(index.hash(doc)?);
            since.extend(index.lives(doc)?.iter().map(|l| l.from));
        }
        out.push((hashes, since));
    }
    Ok(out)
}

#[test]
fn a_cut_file_is_stale_and_an_altered_one_never_answers_wrong() -> Result<()> {
    let dir = folder("damage");
    let history = History::new(8, 30);
    update(&dir, &history.until(20))?;
    update(&dir, &history)?;
    let good = answers(&ready(&dir, &history)?, &history)?;
    let mut names = segments(&dir)?;
    names.push("CURRENT".into());
    let mut seed = 0x9e3779b97f4a7c15u64;
    let (mut found, mut opened) = (0, 0);
    for name in &names {
        let path = dir.join(name);
        let whole = std::fs::read(&path)?;
        for round in 0..200 {
            seed ^= seed << 13;
            seed ^= seed >> 7;
            seed ^= seed << 17;
            let at = seed as usize % whole.len();
            let mut bad = whole.clone();
            // `CURRENT` has no checksum: cut it, which is what a broken disk or copy does.
            let cut = round % 4 == 0 || name == "CURRENT";
            if cut {
                bad.truncate(at);
            } else {
                bad[at] ^= 1 << (seed >> 32 & 7);
            }
            std::fs::write(&path, &bad)?;
            match Shelf::open(&dir, &me(), &history)? {
                State::Stale => {}
                State::Missing => return Err(anyhow!("missing")),
                State::Ready(index) => {
                    assert!(!cut, "{name} cut at {at} opens");
                    opened += 1;
                    match answers(&index, &history) {
                        Ok(answer) => assert_eq!(answer, good, "{name} at {at}"),
                        Err(e) => {
                            assert!(e.is::<Damaged>(), "{name} at {at}: {e:#}");
                            found += 1;
                        }
                    }
                }
            }
        }
        std::fs::write(&path, &whole)?;
    }
    // Opening does not read it all, and queries do notice.
    assert!(opened > 50 && found > 0, "{opened} {found}");
    Ok(())
}

struct Names;

impl Definitions for Names {
    fn version(&self) -> u32 {
        1
    }
    fn worker(&self) -> Worker<'_> {
        Box::new(|_, _, _| Ok(()))
    }
}

/// An index with a byte altered where opening does not look.
fn damaged(name: &str, history: &History) -> Result<PathBuf> {
    let dir = folder(name);
    update(&dir, history)?;
    let path = dir.join(&segments(&dir)?[0]);
    let mut bytes = std::fs::read(&path)?;
    let middle = bytes.len() / 2;
    bytes[middle] ^= 1;
    std::fs::write(&path, bytes)?;
    assert!(ready(&dir, history)?.verify().is_err_and(|e| e.is::<Damaged>()));
    Ok(dir)
}

#[test]
fn damage_is_built_again() -> Result<()> {
    let history = History::new(8, 30);
    // Found by whoever searches.
    let dir = damaged("discard", &history)?;
    Shelf::discard(&dir)?;
    Shelf::discard(&dir)?;
    assert!(matches!(Shelf::open(&dir, &me(), &history)?, State::Missing));
    update(&dir, &history)?;
    ready(&dir, &history)?.verify()?;

    // Found by `update` itself: definitions rewrite the whole segment.
    let dir = damaged("rewrite", &history)?;
    let opts = BuildOptions { definitions: Some(&Names), ..OPTS };
    assert!(Shelf::update(&dir, &history, &me(), opts, &AtomicBool::new(false))?);
    let index = ready(&dir, &history)?;
    index.verify()?;
    assert_eq!(index.definitions(), Some(1));
    check(&index, &history)
}

#[test]
fn stopping_leaves_what_was_there() -> Result<()> {
    let dir = folder("stop");
    let history = History::new(9, 50);
    let stopped = |history: &History, after: usize| -> Result<bool> {
        let stop = std::sync::Arc::new(AtomicBool::new(after == 0));
        let mut source = history.clone();
        source.stop_after = Some((after, stop.clone()));
        source.reads = Default::default();
        Shelf::update(&dir, &source, &me(), OPTS, &stop)
    };
    assert!(!stopped(&history.until(30), 0)?);
    assert!(matches!(Shelf::open(&dir, &me(), &history)?, State::Missing));
    assert!(!stopped(&history.until(30), 5)?);
    assert!(matches!(Shelf::open(&dir, &me(), &history)?, State::Missing));
    update(&dir, &history.until(30))?;
    let before = files(&dir)?;
    for after in [0, 3, 10] {
        assert!(!stopped(&history, after)?);
        assert_eq!(files(&dir)?, before, "after {after} reads");
        assert_eq!(ready(&dir, &history)?.tip(), 30);
    }
    update(&dir, &history)?;
    check(&ready(&dir, &history)?, &history)
}
