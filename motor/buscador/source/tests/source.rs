//! Changes, trees and fingerprints.

mod common;

use std::collections::BTreeMap;

use common::*;
use find_source::Source;
use jig_types::RelPath;

#[test]
fn replaying_the_changes_gives_the_tree_and_only_regular_files() {
    let home = tempfile::tempdir().unwrap();
    let store = create(home.path());
    let source = source(&store);
    assert_eq!(source.tip(), 0);
    let mut tree = BTreeMap::new();
    land(&store, &mut tree, &[("a", Some(file(&store, b"one"))), ("d/b", Some(file(&store, b"two")))]);
    land(&store, &mut tree, &[("a", Some(file(&store, b"three"))), ("l", Some(link(&store, "a")))]);
    // A file that becomes a link is gone for whoever searches.
    land(&store, &mut tree, &[("d/b", Some(link(&store, "../a")))]);
    land(&store, &mut tree, &[("a", None), ("c", Some(file(&store, b"four")))]);
    // The tip is the store's, also for a source made before.
    assert_eq!(source.tip(), 4);

    let mut replayed: BTreeMap<String, (find_source::Hash, u64)> = BTreeMap::new();
    source
        .changes(1, u32::MAX, &mut |info, files| {
            assert_eq!((info.motive.as_str(), info.agent.as_str(), info.task.as_str()), ("why", "agent", "task"));
            for change in files {
                assert_eq!(replayed.get(&change.path).map(|&(hash, _)| hash), change.from);
                match change.to {
                    Some(to) => replayed.insert(change.path.clone(), to),
                    None => replayed.remove(&change.path),
                };
            }
            let files = source.files(info.id)?;
            let expected: Vec<_> = replayed.iter().map(|(path, &(hash, size))| (path.clone(), hash, size)).collect();
            assert_eq!(files, expected, "@{}", info.id);
            Ok(())
        })
        .unwrap();
    assert_eq!(source.files(0).unwrap(), []);
    assert_eq!(source.files(4).unwrap(), [("c".to_string(), hash(b"four"), 4)]);
    assert_eq!(source.change(2).unwrap().time_ms, 1_001);
    assert!(source.files(5).is_err());
    assert!(source.fingerprint(5).is_err());
}

#[test]
fn a_fingerprint_is_of_one_history() {
    let home = tempfile::tempdir().unwrap();
    let store = create(home.path());
    let source = source(&store);
    let empty: BTreeMap<RelPath, _> = BTreeMap::new();
    let first = record(&store, &empty, Vec::new(), "one");
    store.append(&first).unwrap();
    let before = source.fingerprint(1).unwrap();
    assert_eq!(source.fingerprint(1).unwrap(), before);
    assert_eq!(common::source(&store).fingerprint(1).unwrap(), before);
    assert_ne!(source.fingerprint(0).unwrap(), before);

    // Replaced by as many changes, with the same tree and time.
    let mut other = first.clone();
    other.motive = "another".to_string();
    store.replace_initial(&[other]).unwrap();
    assert_ne!(source.fingerprint(1).unwrap(), before);
}
