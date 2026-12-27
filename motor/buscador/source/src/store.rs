//! [`Source`] over a project the process already has open: the log, the trees and the locks are
//! its [`Store`]'s; contents are read by our own [`PackReader`], and by the store what that one does
//! not have.
//!
//! Errors never name a path, a content or a hash: only what failed and jig's kind of error.

use std::cell::RefCell;
use std::os::unix::fs::MetadataExt;
use std::sync::{Arc, Mutex, PoisonError, RwLock};

use anyhow::{Result, anyhow};
use jig_store::Store;
use jig_types::{ChangeOp, Entry, EntryKind, JigError, TxId, TxRecord};

use crate::{ChangeInfo, FileChange, Hash, PackReader, ReaderScratch, Source};

/// What holds the open project.
pub trait HasStore: Send + Sync {
    /// The open trunk to read.
    fn store(&self) -> &Store;
}

/// One trunk of an open project. Its tip is the store's, as it is now.
#[derive(Debug)]
pub struct StoreSource<P> {
    project: P,
    packs: RwLock<Arc<PackReader>>,
    /// The last fingerprint asked for, by log file and change.
    fingerprint: Mutex<Option<((u64, u32), [u8; 32])>>,
}

fn failed(what: &'static str) -> impl FnOnce(JigError) -> anyhow::Error {
    move |e| anyhow!("{what}: {:?}", e.code)
}

/// The hash and size of an entry that is a regular file.
fn file(entry: &Entry) -> Option<(Hash, u64)> {
    matches!(entry.kind, EntryKind::File { .. }).then_some((entry.hash.0, entry.size))
}

fn info(id: u32, record: TxRecord) -> ChangeInfo {
    ChangeInfo {
        id,
        motive: record.motive,
        agent: record.author.agent,
        task: record.task,
        time_ms: record.time_unix_ms,
    }
}

impl<P: HasStore> StoreSource<P> {
    /// Reads the project `project` holds.
    pub fn new(project: P) -> Result<StoreSource<P>> {
        let packs = PackReader::open(&project.store().root_dir().join("blobs"))?;
        Ok(StoreSource {
            project,
            packs: RwLock::new(Arc::new(packs)),
            fingerprint: Mutex::new(None),
        })
    }

    fn packs(&self) -> Arc<PackReader> {
        self.packs.read().unwrap_or_else(PoisonError::into_inner).clone()
    }

    /// Takes up the packs there are now. Cheap when the list did not change (one directory read).
    /// Until then a removed pack stays mapped, and its space on disk taken.
    pub fn refresh(&self) -> Result<()> {
        if let Some(new) = self.packs().reopened()? {
            *self.packs.write().unwrap_or_else(PoisonError::into_inner) = Arc::new(new);
        }
        Ok(())
    }

    /// Asks the system to start reading these contents, without waiting for them.
    pub fn prefetch<'a>(&self, hashes: impl Iterator<Item = &'a Hash>) {
        self.packs().prefetch(hashes);
    }

    /// Reads a content into `out`, reusing what `scratch` holds. Each thread brings its own.
    pub fn read_into(&self, hash: &Hash, out: &mut Vec<u8>, scratch: &mut ReaderScratch) -> Result<()> {
        let own = self.packs().read_into(hash, out, scratch);
        if let Ok(true) = own {
            return Ok(());
        }
        // jig knows of packs made since, rebuilds manifest records, and has the last word on damage.
        *out = self
            .project
            .store()
            .read(&jig_types::Hash(*hash))
            .map_err(failed("a content cannot be read"))?;
        if let Ok(false) = own {
            // It may be in a new pack. The content is already read: a failure here loses nothing.
            let _ = self.refresh();
        }
        Ok(())
    }

    fn record(&self, id: u32) -> Result<TxRecord> {
        self.project.store().record(TxId(id.into())).map_err(failed("a change cannot be read"))
    }
}

impl<P: HasStore> Source for StoreSource<P> {
    fn tip(&self) -> u32 {
        self.project.store().tip().0 as u32
    }

    fn changes(&self, from: u32, to: u32, f: &mut dyn FnMut(&ChangeInfo, &[FileChange]) -> Result<()>) -> Result<()> {
        let mut files = Vec::new();
        // One record at a time: the history is never held whole.
        for id in from.max(1)..=to.min(self.tip()) {
            let mut record = self.record(id)?;
            files.clear();
            for change in std::mem::take(&mut record.changes) {
                let (from, to) = match &change.op {
                    ChangeOp::Add(e) => (None, file(e)),
                    ChangeOp::Modify { from, to } => (file(from), file(to)),
                    ChangeOp::Delete(e) => (file(e), None),
                };
                if from.is_some() || to.is_some() {
                    files.push(FileChange {
                        path: change.path.as_str().to_string(),
                        from: from.map(|(hash, _)| hash),
                        to,
                    });
                }
            }
            f(&info(id, record), &files)?;
        }
        Ok(())
    }

    fn change(&self, id: u32) -> Result<ChangeInfo> {
        Ok(info(id, self.record(id)?))
    }

    fn files(&self, at: u32) -> Result<Vec<(String, Hash, u64)>> {
        let tree = self
            .project
            .store()
            .manifest_at(TxId(at.into()))
            .map_err(failed("a tree cannot be read"))?;
        Ok(tree
            .entries
            .iter()
            .filter_map(|(path, entry)| file(entry).map(|(hash, size)| (path.as_str().to_string(), hash, size)))
            .collect())
    }

    fn fingerprint(&self, at: u32) -> Result<[u8; 32]> {
        let store = self.project.store();
        // The log only grows, except when a history is put in its place, which is a new file: a
        // record of the same file never changes, and is read once.
        let log = std::fs::metadata(store.dir().join("log").join("trunk.log"))?.ino();
        let key = (log, at);
        if let Some((of, digest)) = *self.fingerprint.lock().unwrap_or_else(PoisonError::into_inner)
            && of == key
        {
            return Ok(digest);
        }
        let mut hasher = blake3::Hasher::new();
        let mut add = |bytes: &[u8]| {
            hasher.update(&(bytes.len() as u64).to_le_bytes());
            hasher.update(bytes);
        };
        add(store.info().project_id.as_deref().unwrap_or_default().as_bytes());
        add(store.trunk().as_bytes());
        add(&at.to_le_bytes());
        if at > 0 {
            let record = self.record(at)?;
            add(&record.manifest.0);
            add(&record.time_unix_ms.to_le_bytes());
            add(record.motive.as_bytes());
            add(record.author.agent.as_bytes());
            add(record.task.as_bytes());
        }
        let digest = *hasher.finalize().as_bytes();
        *self.fingerprint.lock().unwrap_or_else(PoisonError::into_inner) = Some((key, digest));
        Ok(digest)
    }

    fn read(&self, hash: &Hash) -> Result<Vec<u8>> {
        thread_local! {
            static SCRATCH: RefCell<ReaderScratch> = RefCell::default();
        }
        let mut out = Vec::new();
        SCRATCH.with_borrow_mut(|scratch| self.read_into(hash, &mut out, scratch))?;
        Ok(out)
    }
}
