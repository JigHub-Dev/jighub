//! The index of one project in its directory. `CURRENT` names the segments in use and says what they index; it is
//! replaced atomically, so whatever stops a writer leaves what was there.

use std::fs::{self, File};
use std::io::{ErrorKind, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};

use anyhow::Result;
use find_source::{Hash, Source};
use serde_json::{Value, json};

use crate::build::{BuildOptions, Stopped, add, build, check_stop};
use crate::codec::Damaged;
use crate::file::FORMAT;
use crate::later::{Budget, add_definitions};
use crate::merge::merge;
use crate::query::Index;

const CURRENT: &str = "CURRENT";
/// Most segments an index keeps.
const MAX_SEGMENTS: usize = 6;
/// A segment is folded into the one below once that one is no more than this many times what is above it, so a
/// small change does not rewrite a big segment.
const RATIO: u64 = 4;

/// Which project an index belongs to: another one under the same name has another.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Identity {
    pub id: String,
    pub created_ms: u64,
}

pub enum State {
    Missing,
    /// It is of another project, history or format, or it is damaged: `update` builds it again.
    Stale,
    /// It may be behind the source: `Index::tip` says how far it goes.
    Ready(Index),
}

pub struct Shelf;

impl Shelf {
    /// Opens the index of `dir`, which must be of this project and of what `source` holds. It checks headers, sizes
    /// and fingerprint only: damage further in is a `Damaged` error of the query that reads it.
    pub fn open(dir: &Path, identity: &Identity, source: &dyn Source) -> Result<State> {
        let Some(mut text) = read(dir)? else { return Ok(State::Missing) };
        loop {
            if let Some(current) = Current::parse(&text, identity)
                && let Some(index) = current.load(dir, source)?
            {
                return Ok(State::Ready(index));
            }
            // A writer may have replaced it while we looked.
            match read(dir)? {
                Some(now) if now != text => text = now,
                _ => return Ok(State::Stale),
            }
        }
    }

    /// Brings the index up to the tip of `source`: adds what is missing, merges segments and then, with an
    /// extractor in `opts`, adds definitions; an index that cannot be used, or turns out to be damaged on the way,
    /// is built again. Returns false if `stop` was set before it finished: what had been committed stays. One
    /// writer per directory at a time.
    pub fn update(
        dir: &Path,
        source: &(dyn Source + Sync),
        identity: &Identity,
        opts: BuildOptions<'_>,
        stop: &AtomicBool,
    ) -> Result<bool> {
        let opts = BuildOptions { stop: Some(stop), ..opts };
        fs::create_dir_all(dir)?;
        clean(dir)?;
        let mut written = write(dir, source, identity, opts);
        if written.as_ref().is_err_and(|e| e.is::<Damaged>()) {
            Shelf::discard(dir)?;
            clean(dir)?;
            written = write(dir, source, identity, opts);
        }
        let done = match written {
            Ok(()) => true,
            // Or whoever takes out the definitions was told so too.
            Err(e) if e.is::<Stopped>() || stop.load(Ordering::Relaxed) => false,
            Err(e) => return Err(e),
        };
        clean(dir)?;
        Ok(done)
    }

    /// Forgets the index, so that the next `update` builds it again: for who found it damaged.
    pub fn discard(dir: &Path) -> Result<()> {
        match fs::remove_file(dir.join(CURRENT)) {
            Ok(()) => Ok(File::open(dir)?.sync_all()?),
            Err(e) if e.kind() == ErrorKind::NotFound => Ok(()),
            Err(e) => Err(e.into()),
        }
    }
}

fn write(dir: &Path, source: &(dyn Source + Sync), identity: &Identity, opts: BuildOptions<'_>) -> Result<()> {
    check_stop(opts.stop)?;
    let current = read(dir)?.and_then(|text| Current::parse(&text, identity));
    let mut usable = match &current {
        Some(current) => current.load(dir, source)?.map(|index| (index, current.segments.clone())),
        None => None,
    };
    // Definitions of two extractors do not mix.
    let wanted = opts.definitions.map(|d| d.version());
    let mixed = |index: &Index| index.definitions().zip(wanted).is_some_and(|(has, want)| has != want);
    if usable.as_ref().is_some_and(|(index, _)| mixed(index)) {
        usable = None;
    }
    // Text first: definitions come afterwards, in batches.
    let text = BuildOptions { definitions: None, ..opts };
    let (mut index, mut names) = match usable {
        Some((index, names)) if index.tip() == source.tip() => (index, names),
        base => {
            let name = fresh(dir)?;
            let mut names = match &base {
                Some((index, names)) => {
                    add(source, index, &dir.join(&name), text)?;
                    names.clone()
                }
                None => {
                    build(source, &dir.join(&name), text)?;
                    Vec::new()
                }
            };
            names.push(name);
            (commit(dir, identity, source, &names)?, names)
        }
    };

    let sizes = names.iter().map(|n| Ok(fs::metadata(dir.join(n))?.len())).collect::<Result<Vec<_>>>()?;
    if let Some(from) = merge_from(&sizes) {
        let name = fresh(dir)?;
        merge(&index, from, &dir.join(&name), opts.stop)?;
        names.truncate(from);
        names.push(name);
        index = commit(dir, identity, source, &names)?;
    }

    if let Some(extractor) = opts.definitions {
        loop {
            check_stop(opts.stop)?;
            // Each segment is rewritten under its own name, atomically.
            let progress = add_definitions(source, &index, extractor, opts, Budget::default())?;
            index = commit(dir, identity, source, &names)?;
            if progress.left == 0 {
                break;
            }
        }
    }
    Ok(())
}

/// Where the merge that the policy asks for starts, if it asks for one.
fn merge_from(sizes: &[u64]) -> Option<usize> {
    let last = sizes.len().checked_sub(1)?;
    let (mut from, mut above) = (last, sizes[last]);
    while from > 0 && (sizes[from - 1] <= above.saturating_mul(RATIO) || from >= MAX_SEGMENTS) {
        from -= 1;
        above += sizes[from];
    }
    (from < last).then_some(from)
}

/// Makes `names` the index.
fn commit(dir: &Path, identity: &Identity, source: &(dyn Source + Sync), names: &[String]) -> Result<Index> {
    let paths: Vec<PathBuf> = names.iter().map(|n| dir.join(n)).collect();
    let index = Index::open(&paths)?;
    let current = json!({
        "format": FORMAT,
        "id": identity.id,
        "created_ms": identity.created_ms,
        "tip": index.tip(),
        "fingerprint": hex(&fingerprint(source, index.tip())?),
        "segments": names,
        "definitions": index.definitions().is_some(),
    });
    let temporary = dir.join("CURRENT.tmp");
    let mut file = File::create(&temporary)?;
    file.write_all(current.to_string().as_bytes())?;
    file.sync_all()?;
    fs::rename(&temporary, dir.join(CURRENT))?;
    File::open(dir)?.sync_all()?;
    Ok(index)
}

fn fingerprint(source: &dyn Source, at: u32) -> Result<Hash> {
    // An empty history has no record to print.
    if at == 0 { Ok([0; 32]) } else { source.fingerprint(at) }
}

fn hex(hash: &Hash) -> String {
    hash.iter().map(|b| format!("{b:02x}")).collect()
}

fn read(dir: &Path) -> Result<Option<Vec<u8>>> {
    match fs::read(dir.join(CURRENT)) {
        Ok(text) => Ok(Some(text)),
        Err(e) if e.kind() == ErrorKind::NotFound => Ok(None),
        Err(e) => Err(e.into()),
    }
}

/// The segment names a `CURRENT` gives, if they are all plain names of segments.
fn named(current: &Value) -> Option<Vec<String>> {
    let plain = |n: &&str| n.ends_with(".seg") && !n.contains('/');
    let names = current["segments"].as_array()?.iter();
    let names: Option<Vec<String>> = names.map(|n| n.as_str().filter(plain).map(str::to_owned)).collect();
    names.filter(|n| !n.is_empty())
}

struct Current {
    tip: u32,
    fingerprint: String,
    segments: Vec<String>,
}

impl Current {
    /// `None` if it cannot be read, or is of another format or project.
    fn parse(text: &[u8], identity: &Identity) -> Option<Current> {
        let v: Value = serde_json::from_slice(text).ok()?;
        if v["format"].as_u64()? != u64::from(FORMAT)
            || v["id"].as_str()? != identity.id
            || v["created_ms"].as_u64()? != identity.created_ms
        {
            return None;
        }
        Some(Current {
            tip: u32::try_from(v["tip"].as_u64()?).ok()?,
            fingerprint: v["fingerprint"].as_str()?.to_owned(),
            segments: named(&v)?,
        })
    }

    /// The index it names, `None` if that is not what `source` holds or a file does not open.
    fn load(&self, dir: &Path, source: &dyn Source) -> Result<Option<Index>> {
        if self.tip > source.tip() || hex(&fingerprint(source, self.tip)?) != self.fingerprint {
            return Ok(None);
        }
        let paths: Vec<PathBuf> = self.segments.iter().map(|n| dir.join(n)).collect();
        Ok(Index::open(&paths).ok().filter(|index| index.tip() == self.tip))
    }
}

/// A segment name no file of `dir` has.
fn fresh(dir: &Path) -> Result<String> {
    let mut last = 0u64;
    for entry in fs::read_dir(dir)? {
        let name = entry?.file_name();
        let number = name.to_str().and_then(|n| n.split('.').next()).and_then(|n| n.parse::<u64>().ok());
        last = last.max(number.unwrap_or(0));
    }
    Ok(format!("{:08}.seg", last + 1))
}

/// Removes what `CURRENT` does not name: replaced segments and what a stopped writer left.
fn clean(dir: &Path) -> Result<()> {
    let current = read(dir)?.and_then(|text| serde_json::from_slice::<Value>(&text).ok());
    let keep = current.as_ref().and_then(named).unwrap_or_default();
    for entry in fs::read_dir(dir)? {
        let entry = entry?;
        let name = entry.file_name();
        let Some(name) = name.to_str() else { continue };
        let ours = name.contains(".seg") || name.starts_with("CURRENT.");
        if ours && !keep.iter().any(|k| k == name) {
            match fs::remove_file(entry.path()) {
                Err(e) if e.kind() != ErrorKind::NotFound => return Err(e.into()),
                _ => {}
            }
        }
    }
    Ok(())
}
