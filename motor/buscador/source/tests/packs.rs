//! Contents, loose and packed, against what jig reads; repacks under a reader; damage.

mod common;

use std::collections::{BTreeMap, HashMap};
use std::io::Write;
use std::os::unix::fs::{FileExt, PermissionsExt};
use std::path::Path;
use std::sync::atomic::{AtomicBool, Ordering};

use common::*;
use find_source::{Hash, PackReader, ReaderScratch, Source};
use jig_store::Store;

/// Versions of a few files, one change each: what to read and the bases to pack them against.
fn history(store: &Store, versions: std::ops::Range<usize>) -> (Vec<Vec<u8>>, HashMap<jig_types::Hash, jig_types::Hash>) {
    let mut tree = BTreeMap::new();
    let mut contents = Vec::new();
    let mut hints = HashMap::new();
    let mut last = [None; 3];
    for version in versions {
        for (seed, last) in last.iter_mut().enumerate() {
            let content = text(seed, version);
            let entry = file(store, &content);
            if let Some(base) = last.replace(entry.hash) {
                hints.insert(entry.hash, base);
            }
            land(store, &mut tree, &[(&format!("f{seed}"), Some(entry))]);
            contents.push(content);
        }
    }
    // Too small to compress, and empty.
    for content in [b"small".to_vec(), Vec::new()] {
        let entry = file(store, &content);
        land(store, &mut tree, &[("small", Some(entry))]);
        contents.push(content);
    }
    (contents, hints)
}

/// Our reader alone has every content, and it is what jig reads.
fn own_reads_all(store: &Store, contents: &[Vec<u8>]) {
    let reader = PackReader::open(&store.root_dir().join("blobs")).unwrap();
    // A tiny cache too, so that chains are also walked whole.
    for mut scratch in [ReaderScratch::default(), ReaderScratch::with_base_cache(64 << 10)] {
        let mut out = Vec::new();
        for content in contents {
            let hash = hash(content);
            assert!(reader.read_into(&hash, &mut out, &mut scratch).unwrap());
            assert_eq!(&out, content);
            assert_eq!(out, store.read(&jig_types::Hash(hash)).unwrap());
        }
    }
}

#[test]
fn loose_and_packed_contents_read_as_jig_reads_them() {
    let home = tempfile::tempdir().unwrap();
    let store = create(home.path());
    let (contents, hints) = history(&store, 0..12);
    own_reads_all(&store, &contents);
    let before = source(&store);
    repack(&store, &hints);
    own_reads_all(&store, &contents);
    // A source made before the pack finds the loose files gone and still reads everything.
    for content in &contents {
        assert_eq!(&before.read(&hash(content)).unwrap(), content);
    }
    assert!(before.read(&hash(b"never stored")).is_err());
}

#[test]
fn a_repack_under_readers_is_not_noticed() {
    let home = tempfile::tempdir().unwrap();
    let store = create(home.path());
    let (contents, hints) = history(&store, 0..6);
    repack(&store, &hints);
    let source = source(&store);
    let done = AtomicBool::new(false);
    std::thread::scope(|scope| {
        for _ in 0..2 {
            scope.spawn(|| {
                while !done.load(Ordering::Relaxed) {
                    for content in &contents {
                        assert_eq!(&source.read(&hash(content)).unwrap(), content);
                    }
                }
            });
        }
        // Each round writes a new pack and removes the one before.
        for round in 1..5 {
            let (more, hints) = history(&store, round * 10..round * 10 + 3);
            repack(&store, &hints);
            source.refresh().unwrap();
            for content in &more {
                assert_eq!(&source.read(&hash(content)).unwrap(), content);
            }
        }
        done.store(true, Ordering::Relaxed);
    });
}

/// Where the record of a content starts, from the index: entries of 97 bytes after 56.
fn offset_of(idx: &Path, hash: &Hash) -> u64 {
    let raw = std::fs::read(idx).unwrap();
    let entry = raw[56..raw.len() - 32].chunks_exact(97).find(|e| &e[..32] == hash).unwrap();
    u64::from_le_bytes(entry[32..40].try_into().unwrap())
}

fn overwrite(path: &Path, damage: impl FnOnce(&std::fs::File)) {
    // In place: jig's open pack sees it too.
    std::fs::set_permissions(path, std::fs::Permissions::from_mode(0o644)).unwrap();
    let mut file = std::fs::OpenOptions::new().read(true).write(true).open(path).unwrap();
    damage(&file);
    file.flush().unwrap();
}

fn flip(file: &std::fs::File, at: u64) {
    let mut byte = [0];
    file.read_exact_at(&mut byte, at).unwrap();
    file.write_all_at(&[!byte[0]], at).unwrap();
}

#[test]
fn a_damaged_pack_is_an_error_that_names_nothing() {
    for (round, case) in ["no records", "no entries", "one header"].into_iter().enumerate() {
        let home = tempfile::tempdir().unwrap();
        let store = create(home.path());
        // Contents of its own in each case: jig keeps what it read in a cache of the process.
        let (contents, hints) = history(&store, 100 * (round + 1)..100 * (round + 1) + 4);
        repack(&store, &hints);
        match case {
            "no records" => overwrite(&pack_file(&store, "pack"), |file| file.set_len(8).unwrap()),
            // The header of the index stays: its entries are gone.
            "no entries" => overwrite(&pack_file(&store, "idx"), |file| file.set_len(56).unwrap()),
            _ => {
                let at = offset_of(&pack_file(&store, "idx"), &hash(&contents[0]));
                overwrite(&pack_file(&store, "pack"), |file| flip(file, at));
            }
        }
        let source = source(&store);
        let mut failed = 0;
        for content in &contents {
            let hash = hash(content);
            match source.read(&hash) {
                Ok(read) => assert_eq!(&read, content),
                Err(e) => {
                    let message = format!("{e:#}");
                    assert!(!message.contains(&blake3::Hash::from_bytes(hash).to_hex()[..8]), "{message}");
                    assert!(!message.contains('/'), "{message}");
                    failed += 1;
                }
            }
        }
        assert!(failed > 0, "{case}");
    }
}
