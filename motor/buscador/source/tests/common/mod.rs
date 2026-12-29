//! A project built with jig's public API in a temporary folder.
#![allow(dead_code)]

use std::collections::{BTreeMap, HashMap};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use find_source::{Hash, HasStore, StoreSource};
use jig_store::{RepackOptions, Store};
use jig_types::{Author, Change, ChangeOp, Dossier, Entry, EntryKind, Manifest, RelPath, TxId, TxKind, TxRecord};

pub struct Open(pub Arc<Store>);

impl HasStore for Open {
    fn store(&self) -> &Store {
        &self.0
    }
}

pub fn create(home: &Path) -> Arc<Store> {
    Arc::new(Store::create(home, "p").unwrap())
}

pub fn source(store: &Arc<Store>) -> StoreSource<Open> {
    StoreSource::new(Open(store.clone())).unwrap()
}

pub fn file(store: &Store, content: &[u8]) -> Entry {
    Entry {
        kind: EntryKind::File { executable: false },
        hash: store.put_bytes(content).unwrap(),
        size: content.len() as u64,
        mode: None,
    }
}

pub fn link(store: &Store, target: &str) -> Entry {
    Entry {
        kind: EntryKind::Symlink,
        ..file(store, target.as_bytes())
    }
}

pub fn record(store: &Store, tree: &BTreeMap<RelPath, Entry>, changes: Vec<Change>, motive: &str) -> TxRecord {
    let tip = store.tip().0;
    let manifest = Manifest::from_entries(tree.clone()).unwrap();
    TxRecord {
        id: TxId(tip + 1),
        parent: TxId(tip),
        manifest: store.put_manifest(&manifest).unwrap(),
        changes,
        kind: TxKind::Land,
        motive: motive.to_string(),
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

/// Appends the change that turns `tree` into what `edits` say (`None` removes a path).
pub fn land(store: &Store, tree: &mut BTreeMap<RelPath, Entry>, edits: &[(&str, Option<Entry>)]) {
    let mut changes = Vec::new();
    for (path, new) in edits {
        let path = RelPath::new(path).unwrap();
        let op = match (tree.get(&path).cloned(), new.clone()) {
            (None, Some(to)) => ChangeOp::Add(to),
            (Some(from), Some(to)) => ChangeOp::Modify { from, to },
            (Some(from), None) => ChangeOp::Delete(from),
            (None, None) => continue,
        };
        match new {
            Some(entry) => tree.insert(path.clone(), entry.clone()),
            None => tree.remove(&path),
        };
        changes.push(Change { path, op });
    }
    let record = record(store, tree, changes, "why");
    store.sync_blobs().unwrap();
    store.append(&record).unwrap();
}

/// Text that compresses and whose versions make good deltas; `version` changes a few lines.
pub fn text(seed: usize, version: usize) -> Vec<u8> {
    (0..400)
        .map(|line| {
            let v = if line % 97 == 0 { version } else { 0 };
            format!("fn item_{seed}_{line}() {{ value({v}) }}\n")
        })
        .collect::<String>()
        .into_bytes()
}

pub fn hash(content: &[u8]) -> Hash {
    *blake3::hash(content).as_bytes()
}

/// Packs every loose blob, each against the one `hints` names.
pub fn repack(store: &Store, hints: &HashMap<jig_types::Hash, jig_types::Hash>) {
    store.mark_packs_allowed().unwrap();
    store
        .blobs()
        .repack(&RepackOptions {
            grace: Duration::ZERO,
            max_depth: jig_store::DEFAULT_MAX_DEPTH,
            is_live: &|_| true,
            keep_loose: &|_| false,
            hints,
            dry_run: false,
            max_loose_bytes: None,
            keep_old_packs: false,
            cache_bytes: 1 << 24,
            pause: &|| {},
        })
        .unwrap();
}

/// The one file of the packs folder with this extension.
pub fn pack_file(store: &Store, extension: &str) -> PathBuf {
    let mut found: Vec<PathBuf> = std::fs::read_dir(store.root_dir().join("blobs").join("packs"))
        .unwrap()
        .map(|item| item.unwrap().path())
        .filter(|path| path.extension().is_some_and(|e| e == extension))
        .collect();
    assert_eq!(found.len(), 1);
    found.remove(0)
}
