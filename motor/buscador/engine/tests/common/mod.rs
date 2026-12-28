//! A project in a temporary store, built with jig's public API.
#![allow(dead_code)]

use std::collections::{BTreeMap, HashSet};
use std::sync::atomic::AtomicBool;
use std::sync::{Arc, Mutex};

use anyhow::{Result, bail};
use find_engine::{Answer, Contents, Engine, Limits, Query, Scope, SymbolDefinitions};
use find_index::{BuildOptions, Index, build};
use find_source::{ChangeInfo, FileChange, HasStore, Hash, Source, StoreSource};
use jig_store::{Store, TrunkMeta};
use jig_types::{Author, Change, ChangeOp, Dossier, Entry, EntryKind, Manifest, RelPath, TxId, TxKind, TxRecord};

static NEVER: AtomicBool = AtomicBool::new(false);

pub struct Open(Arc<Store>);

impl HasStore for Open {
    fn store(&self) -> &Store {
        &self.0
    }
}

pub struct Project {
    home: Arc<tempfile::TempDir>,
    store: Arc<Store>,
    tree: BTreeMap<RelPath, Entry>,
}

impl Project {
    pub fn new() -> Project {
        let home = tempfile::tempdir().unwrap();
        let store = Arc::new(Store::create(home.path(), "p").unwrap());
        Project {
            home: Arc::new(home),
            store,
            tree: BTreeMap::new(),
        }
    }

    pub fn tip(&self) -> u32 {
        self.store.tip().0 as u32
    }

    /// Another trunk, born from the tip.
    pub fn branch(&self, name: &str) -> Project {
        let meta = TrunkMeta {
            name: name.to_string(),
            purpose: "test".to_string(),
            origin_trunk: "principal".to_string(),
            origin_tx: self.store.tip().0,
            created_by: None,
            created_unix_ms: 0,
            keep: false,
            closed_unix_ms: None,
            closed_reason: None,
            grafted_to: None,
            warned_unix_ms: None,
        };
        let changes = self.tree.iter().map(|(path, entry)| Change {
            path: path.clone(),
            op: ChangeOp::Add(entry.clone()),
        });
        let first = record(&self.store, 0, self.tree.clone(), changes.collect());
        self.store.sync_blobs().unwrap();
        Project {
            home: self.home.clone(),
            store: Arc::new(self.store.create_trunk(&meta, &first).unwrap()),
            tree: self.tree.clone(),
        }
    }

    /// One change; `None` removes a path.
    pub fn land(&mut self, edits: &[(&str, Option<Vec<u8>>)]) {
        let mut changes = Vec::new();
        for (path, content) in edits {
            let path = RelPath::new(path).unwrap();
            let new = content.as_ref().map(|c| Entry {
                kind: EntryKind::File { executable: false },
                hash: self.store.put_bytes(c).unwrap(),
                size: c.len() as u64,
                mode: None,
            });
            let op = match (self.tree.get(&path).cloned(), new) {
                (None, Some(to)) => ChangeOp::Add(to),
                (Some(from), Some(to)) => ChangeOp::Modify { from, to },
                (Some(from), None) => ChangeOp::Delete(from),
                (None, None) => continue,
            };
            match new {
                Some(entry) => self.tree.insert(path.clone(), entry),
                None => self.tree.remove(&path),
            };
            changes.push(Change { path, op });
        }
        let record = record(&self.store, self.store.tip().0, self.tree.clone(), changes);
        self.store.sync_blobs().unwrap();
        self.store.append(&record).unwrap();
    }

    pub fn source(&self) -> Failing {
        Failing {
            inner: StoreSource::new(Open(self.store.clone())).unwrap(),
            bad: HashSet::new(),
            asked: Default::default(),
        }
    }

    /// An index of the history as it is now.
    pub fn index(&self) -> Index {
        let options = BuildOptions {
            definitions: Some(&SymbolDefinitions(&NEVER)),
            ..BuildOptions::default()
        };
        self.build("seg", options)
    }

    /// The same without definitions, so that every file is parsed.
    pub fn bare_index(&self) -> Index {
        self.build("bare", BuildOptions::default())
    }

    fn build(&self, name: &str, options: BuildOptions) -> Index {
        let path = self.home.path().join(format!("{}.{name}", self.tip()));
        build(&self.source(), &path, options).unwrap();
        Index::open(&[path]).unwrap()
    }
}

/// The change after `tip`.
fn record(store: &Store, tip: u64, tree: BTreeMap<RelPath, Entry>, changes: Vec<Change>) -> TxRecord {
    let manifest = Manifest::from_entries(tree).unwrap();
    TxRecord {
        id: TxId(tip + 1),
        parent: TxId(tip),
        manifest: store.put_manifest(&manifest).unwrap(),
        changes,
        kind: TxKind::Land,
        motive: "why".to_string(),
        task: "task".to_string(),
        author: Author {
            agent: "agent".to_string(),
            model: None,
            human: None,
            responsible: None,
        },
        folder: None,
        time_unix_ms: 1_000 + tip,
        dossier: Dossier::default(),
        by_verifier: false,
    }
}

/// The source, but some contents cannot be read.
pub struct Failing {
    inner: StoreSource<Open>,
    pub bad: HashSet<Hash>,
    /// What was asked ahead of being read.
    pub asked: Arc<Mutex<HashSet<Hash>>>,
}

impl Source for Failing {
    fn tip(&self) -> u32 {
        self.inner.tip()
    }
    fn changes(&self, from: u32, to: u32, f: &mut dyn FnMut(&ChangeInfo, &[FileChange]) -> Result<()>) -> Result<()> {
        self.inner.changes(from, to, f)
    }
    fn change(&self, id: u32) -> Result<ChangeInfo> {
        self.inner.change(id)
    }
    fn files(&self, at: u32) -> Result<Vec<(String, Hash, u64)>> {
        self.inner.files(at)
    }
    fn fingerprint(&self, at: u32) -> Result<[u8; 32]> {
        self.inner.fingerprint(at)
    }
    fn read(&self, hash: &Hash) -> Result<Vec<u8>> {
        if self.bad.contains(hash) {
            bail!("unreadable");
        }
        self.inner.read(hash)
    }
}

impl Contents for Failing {
    fn prefetch(&self, hashes: &mut dyn Iterator<Item = &Hash>) {
        self.asked.lock().unwrap().extend(hashes);
    }
}

pub fn ask(engine: &Engine<Failing>, query: &Query, limits: &Limits, hides: Option<&dyn Fn(&str) -> bool>) -> Result<Answer> {
    engine.search(query, limits, &Scope { hides }, &|| false)
}
