//! A `Shelf::update` killed at any moment leaves the index there was or a newer one, and the next one finishes.
//!
//! The test runs itself as a child that does one operation, and kills it after a random while.

use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::OnceLock;
use std::sync::atomic::AtomicBool;
use std::time::{Duration, Instant};

use anyhow::{Result, anyhow, ensure};
use find_index::{BuildOptions, Definitions, Identity, Place, Shelf, State, Worker};
use find_source::{ChangeInfo, FileChange, Hash, Source};

const CHANGES: u32 = 60;
const BASE: u32 = 40;

/// Each change writes one new file of its own words.
struct Made(u32);

impl Made {
    /// Contents and their hashes, made once per process.
    fn all() -> &'static [(Hash, Vec<u8>)] {
        static ALL: OnceLock<Vec<(Hash, Vec<u8>)>> = OnceLock::new();
        ALL.get_or_init(|| {
            (1..=CHANGES)
                .map(|n| {
                    let line = |i: u32| format!("fn w{:x}\n", (n * 7919 + i).wrapping_mul(2654435761));
                    let text = std::iter::once("fn name7\n".into()).chain((0..400).map(line)).collect::<String>().into_bytes();
                    (*blake3::hash(&text).as_bytes(), text)
                })
                .collect()
        })
    }
}

impl Source for Made {
    fn tip(&self) -> u32 {
        self.0
    }
    fn changes(&self, from: u32, to: u32, f: &mut dyn FnMut(&ChangeInfo, &[FileChange]) -> Result<()>) -> Result<()> {
        for n in from..=to {
            let (hash, text) = &Self::all()[n as usize - 1];
            let to = Some((*hash, text.len() as u64));
            f(&self.change(n)?, &[FileChange { path: format!("f{n}"), from: None, to }])?;
        }
        Ok(())
    }
    fn change(&self, id: u32) -> Result<ChangeInfo> {
        Ok(ChangeInfo { id, motive: String::new(), agent: String::new(), task: String::new(), time_ms: 0 })
    }
    fn read(&self, hash: &Hash) -> Result<Vec<u8>> {
        let found = Self::all().iter().find(|(h, _)| h == hash).ok_or_else(|| anyhow!("no content"))?;
        Ok(found.1.clone())
    }
    fn files(&self, at: u32) -> Result<Vec<(String, Hash, u64)>> {
        Ok((1..=at)
            .map(|n| {
                let (hash, text) = &Self::all()[n as usize - 1];
                (format!("f{n}"), *hash, text.len() as u64)
            })
            .collect())
    }
    fn fingerprint(&self, at: u32) -> Result<Hash> {
        Ok(*blake3::hash(&at.to_le_bytes()).as_bytes())
    }
}

struct Names;

impl Definitions for Names {
    fn version(&self) -> u32 {
        1
    }
    fn worker(&self) -> Worker<'_> {
        Box::new(|_, content, out: &mut Vec<Place>| {
            let mut at = 0;
            for (line, text) in (1..).zip(content.split_inclusive(|&b| b == b'\n').take(50)) {
                // The name follows "fn ".
                let len = text.len() as u32 - 4;
                out.push(Place { at: at + 3, len, first_line: line, last_line: line, kind: 0 });
                at += len + 4;
            }
            Ok(())
        })
    }
}

const OPTS: BuildOptions<'static> =
    BuildOptions { threads: 3, definitions: None, definitions_history: false, stop: None };

fn identity() -> Identity {
    Identity { id: "p".into(), created_ms: 1 }
}

/// Up to `tip`, with or without definitions.
fn update(dir: &Path, tip: u32, define: bool) -> Result<()> {
    let opts = BuildOptions { definitions: define.then_some(&Names as &dyn Definitions), ..OPTS };
    ensure!(Shelf::update(dir, &Made(tip), &identity(), opts, &AtomicBool::new(false))?, "stopped");
    Ok(())
}

/// What the index answers: how far it goes, the documents with a gram and those with a definition. `None` if
/// there is no index.
fn state(dir: &Path) -> Result<Option<(u32, Vec<u32>, usize)>> {
    let index = match Shelf::open(dir, &identity(), &Made(CHANGES))? {
        State::Missing => return Ok(None),
        State::Stale => return Err(anyhow!("a stopped writer left a stale index")),
        State::Ready(index) => index,
    };
    let mut docs = Vec::new();
    for (from, to) in index.matching_runs(&find_grams::Plan::Gram(u32::from_be_bytes(*b"\0fn ")), None)? {
        docs.extend(from..to);
    }
    let found = index.definition_candidates(b"name7", None, None)?;
    Ok(Some((index.tip(), docs, found.defining.len())))
}

fn copy(from: &Path, to: &Path) -> Result<()> {
    let _ = std::fs::remove_dir_all(to);
    std::fs::create_dir_all(to)?;
    for e in std::fs::read_dir(from)? {
        let e = e?;
        std::fs::copy(e.path(), to.join(e.file_name()))?;
    }
    Ok(())
}

#[test]
fn killed_writers_leave_a_whole_index() -> Result<()> {
    if let Ok(op) = std::env::var("KILL_OP") {
        let (tip, define) = op.split_once(' ').unwrap_or_default();
        return update(Path::new(&std::env::var("KILL_DIR")?), tip.parse()?, define == "true");
    }
    let root = std::env::temp_dir().join(format!("find-index-test-{}-killed", std::process::id()));
    let (before, work) = (root.join("before"), root.join("work"));
    let _ = std::fs::remove_dir_all(&root);
    std::fs::create_dir_all(&before)?;
    let mut seed = 0x9e3779b97f4a7c15u64;
    // A first build, what comes on top (small and big enough to be merged), and definitions.
    for (tip, define) in [(BASE, false), (BASE + 1, false), (CHANGES, false), (CHANGES, true)] {
        let op = format!("{tip} {define}");
        let child = || {
            let mut c = Command::new(std::env::current_exe().unwrap());
            c.args(["killed_writers_leave_a_whole_index", "--exact", "--test-threads=1"])
                .env("KILL_OP", &op)
                .env("KILL_DIR", &work)
                .stdout(Stdio::null())
                .stderr(Stdio::null());
            c
        };
        copy(&before, &work)?;
        let old = state(&work)?;
        let started = Instant::now();
        ensure!(child().status()?.success(), "{op} failed");
        let whole = started.elapsed();
        let new = state(&work)?;
        let mut cut = 0;
        for round in 0..30 {
            copy(&before, &work)?;
            seed ^= seed << 13;
            seed ^= seed >> 7;
            seed ^= seed << 17;
            let wait = whole.mul_f64((seed % 1000) as f64 / 1000.0);
            let mut c = child().spawn()?;
            let deadline = Instant::now() + wait;
            while Instant::now() < deadline && c.try_wait()?.is_none() {
                std::thread::sleep(Duration::from_micros(200));
            }
            let _ = c.kill();
            c.wait()?;
            let now = state(&work).map_err(|e| e.context(format!("{op}, round {round}")))?;
            if now != new {
                // The old answers, or between the steps of this update.
                let tips = [old.as_ref().map(|s| s.0), Some(tip)];
                ensure!(tips.contains(&now.as_ref().map(|s| s.0)), "{op}, round {round}: {now:?}");
                cut += 1;
                update(&work, tip, define)?;
                ensure!(state(&work)? == new, "{op}, round {round}: finishing does not end the same");
            }
        }
        ensure!(cut > 0, "{op}: never cut");
        update(&before, tip, define)?;
    }
    std::fs::remove_dir_all(&root)?;
    Ok(())
}
