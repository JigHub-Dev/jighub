//! The index against a naive check over sets, on histories made at random from a fixed seed.

use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::path::{Path, PathBuf};

use anyhow::{Result, anyhow};
use find_grams::{Gram, Plan, Scratch, doc_grams};
use find_index::{
    BuildOptions, Budget, Damaged, Definitions, Hit, Index, Place, SKIP, add, add_definitions, build, chunks,
    definition_term, merge,
};
use find_source::{ChangeInfo, FileChange, Hash, Source, is_text};

struct Rng(u64);

impl Rng {
    fn next(&mut self) -> u64 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        self.0
    }
    fn below(&mut self, n: usize) -> usize {
        (self.next() % n as u64) as usize
    }
}

#[derive(Default, Clone)]
struct Memory {
    changes: Vec<Vec<FileChange>>,
    contents: HashMap<Hash, Vec<u8>>,
    /// Path to content after each change.
    states: Vec<BTreeMap<String, Hash>>,
}

impl Memory {
    /// The history up to change `tip`.
    fn until(&self, tip: usize) -> Memory {
        Memory {
            changes: self.changes[..tip].to_vec(),
            contents: self.contents.clone(),
            states: self.states[..tip].to_vec(),
        }
    }
}

impl Source for Memory {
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
        self.contents.get(hash).cloned().ok_or_else(|| anyhow!("no content"))
    }
    fn files(&self, at: u32) -> Result<Vec<(String, Hash, u64)>> {
        let state = &self.states[at as usize - 1];
        Ok(state.iter().map(|(p, h)| (p.clone(), *h, self.contents[h].len() as u64)).collect())
    }
    fn fingerprint(&self, at: u32) -> Result<Hash> {
        Ok(*blake3::hash(format!("{:?}", &self.changes[..at as usize]).as_bytes()).as_bytes())
    }
}

/// Every hit of `matching_iter` at once.
fn matching(index: &Index, plan: &Plan, at: Option<u32>, skip: Option<u64>) -> Result<Option<Vec<Hit>>> {
    index.matching_iter(plan, at, true, skip)?.map(Iterator::collect).transpose()
}

/// Documents alive at `at` that may match, each gram anywhere in them.
fn candidates(index: &Index, plan: &Plan, at: Option<u32>, skip: Option<u64>) -> Result<Vec<u32>> {
    let change = at.unwrap_or_else(|| index.tip());
    let mut out = Vec::new();
    for (from, to) in index.matching_runs(plan, skip)? {
        for doc in from..to {
            let alive = |l: &find_index::Life| l.from <= change && l.to.is_none_or(|to| change <= to);
            if !index.is_binary(doc)? && index.lives(doc)?.iter().any(alive) {
                out.push(doc);
            }
        }
    }
    Ok(out)
}

const WORDS: [&str; 24] = [
    "alpha", "beta", "gamma", "delta", "epsilon", "zeta", "theta", "kappa", "lambda", "sigma", "omega", "fn", "let",
    "return", "struct", "impl", "match", "while", "index", "segment", "posting", "gram", "merge", "lineage",
];

fn line(rng: &mut Rng) -> String {
    let mut l: Vec<String> = (0..1 + rng.below(4)).map(|_| WORDS[rng.below(WORDS.len())].to_owned()).collect();
    if rng.below(3) == 0 {
        l.push(format!("v{}", rng.below(5000)));
    }
    l.join(" ")
}

/// Adds, edits, removals, renames, reverts and copies.
fn history(seed: u64, changes: usize) -> Memory {
    let mut rng = Rng(seed);
    let mut mem = Memory::default();
    let mut state: BTreeMap<String, Hash> = BTreeMap::new();
    let mut old: Vec<Hash> = Vec::new();
    for _ in 0..changes {
        let mut files: Vec<FileChange> = Vec::new();
        let mut touched = BTreeSet::new();
        for _ in 0..1 + rng.below(5) {
            let existing: Vec<String> = state.keys().cloned().collect();
            let kind = if existing.is_empty() { 0 } else { rng.below(10) };
            let path = if kind < 2 {
                format!("dir{}/f{}.txt", rng.below(4), rng.below(40))
            } else {
                existing[rng.below(existing.len())].clone()
            };
            if !touched.insert(path.clone()) {
                continue;
            }
            let from = state.get(&path).copied();
            let new: Option<Vec<u8>> = match kind {
                2 => None,
                3 if !old.is_empty() => Some(mem.contents[&old[rng.below(old.len())]].clone()),
                4 => Some(mem.contents[&state[&existing[rng.below(existing.len())]]].clone()),
                _ => {
                    let mut text: Vec<String> = from.map_or_else(Vec::new, |h| {
                        String::from_utf8_lossy(&mem.contents[&h]).lines().map(str::to_owned).collect()
                    });
                    for _ in 0..1 + rng.below(4) {
                        let at = rng.below(text.len() + 1);
                        if rng.below(4) == 0 && at < text.len() {
                            text.remove(at);
                        } else {
                            text.insert(at, line(&mut rng));
                        }
                    }
                    let mut bytes = text.join("\n").into_bytes();
                    match rng.below(60) {
                        0 | 1 => bytes.push(0),
                        2 => bytes.push(0xFF),
                        _ => {}
                    }
                    Some(bytes)
                }
            };
            let to = new.map(|bytes| {
                let hash: Hash = *blake3::hash(&bytes).as_bytes();
                let size = bytes.len() as u64;
                mem.contents.insert(hash, bytes);
                old.push(hash);
                (hash, size)
            });
            match to {
                Some((h, _)) => state.insert(path.clone(), h),
                None => state.remove(&path),
            };
            files.push(FileChange { path, from, to });
        }
        mem.changes.push(files);
        mem.states.push(state.clone());
    }
    mem
}

fn folder(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("find-index-test-{}-{name}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

const SMALL: BuildOptions = BuildOptions { threads: 3, definitions: None, definitions_history: false, stop: None };

fn grams(content: &[u8], scratch: &mut Scratch) -> Option<BTreeSet<Gram>> {
    (is_text(content)).then(|| {
        let mut out = Vec::new();
        doc_grams(content, scratch, &mut out);
        out.into_iter().collect()
    })
}

fn holds(plan: &Plan, set: &BTreeSet<Gram>) -> bool {
    match plan {
        Plan::All => true,
        Plan::Nothing => false,
        Plan::Gram(g) => set.contains(g),
        Plan::And(p) => p.iter().all(|p| holds(p, set)),
        Plan::Or(p) => p.iter().any(|p| holds(p, set)),
    }
}

fn plan_of(rng: &mut Rng, pool: &[Gram], depth: usize) -> Plan {
    let gram = |rng: &mut Rng| match rng.below(20) {
        0 => Plan::Gram(rng.below(1 << 24) as u32),
        _ => Plan::Gram(pool[rng.below(pool.len())]),
    };
    if depth == 0 {
        return gram(rng);
    }
    match rng.below(9) {
        // A long choice, as a character class gives: it is read in one pass over the dictionary.
        8 => Plan::Or((0..50 + rng.below(400)).map(|_| gram(rng)).collect()),
        0 => Plan::All,
        1 => Plan::Nothing,
        2 | 3 => Plan::And((0..2 + rng.below(3)).map(|_| plan_of(rng, pool, depth - 1)).collect()),
        4 | 5 => Plan::Or((0..2 + rng.below(3)).map(|_| plan_of(rng, pool, depth - 1)).collect()),
        _ => gram(rng),
    }
}

/// A few big files, edited, copied, reverted and removed, next to small ones.
fn big_history(seed: u64, changes: usize) -> Memory {
    let mut rng = Rng(seed);
    let mut mem = history(seed, changes);
    // Words that are rare, so that chunks differ in what they hold.
    let rare = |rng: &mut Rng| {
        let word: String = (0..6).map(|_| char::from(b'a' + rng.below(26) as u8)).collect();
        format!("{} {word}", line(rng))
    };
    let mut files: BTreeMap<String, Vec<String>> = BTreeMap::new();
    for change in 0..changes {
        let path = format!("big/b{}.txt", rng.below(3));
        let from = mem.states[change].get(&path).copied().or_else(|| {
            (0..change).rev().find_map(|c| mem.states[c].get(&path).copied())
        });
        let remove = from.is_some() && rng.below(12) == 0;
        let text = files.entry(path.clone()).or_insert_with(|| {
            let lines = 6000 + rng.below(6000);
            (0..lines).map(|i| if i % 200 == 0 { rare(&mut rng) } else { line(&mut rng) }).collect()
        });
        for _ in 0..1 + rng.below(3) {
            let at = rng.below(text.len());
            match rng.below(8) {
                0 => drop(text.drain(at..(at + 1 + rng.below(3000)).min(text.len()))),
                1 => {
                    let more: Vec<String> = (0..rng.below(3000)).map(|_| line(&mut rng)).collect();
                    text.splice(at..at, more);
                }
                _ => text.insert(at, rare(&mut rng)),
            }
            if text.is_empty() {
                text.push(rare(&mut rng));
            }
        }
        let now = mem.changes[..change].iter().flatten().rfind(|f| f.path == path).and_then(|f| f.to);
        let to = (!remove).then(|| {
            let bytes = text.join("\n").into_bytes();
            let hash: Hash = *blake3::hash(&bytes).as_bytes();
            let size = bytes.len() as u64;
            mem.contents.insert(hash, bytes);
            (hash, size)
        });
        mem.changes[change].push(FileChange { path: path.clone(), from: now.map(|t| t.0), to });
        for state in &mut mem.states[change..] {
            match to {
                Some((h, _)) => state.insert(path.clone(), h),
                None => state.remove(&path),
            };
        }
    }
    mem
}

/// `matching` must give the documents with a chunk that holds the plan, and those chunks.
fn check_matching(index: &Index, mem: &Memory, seed: u64) -> Result<()> {
    let mut scratch = Scratch::default();
    type Chunks = Vec<(std::ops::Range<u64>, BTreeSet<Gram>)>;
    let sets: HashMap<Hash, Option<Chunks>> = mem
        .contents
        .iter()
        .map(|(h, c)| {
            let parts = (is_text(c)).then(|| {
                chunks(c)
                    .into_iter()
                    .map(|r| (r.start as u64..r.end as u64, grams(&c[r], &mut scratch).unwrap()))
                    .collect()
            });
            (*h, parts)
        })
        .collect();
    let mut pool: Vec<Gram> = sets.values().flatten().flatten().flat_map(|c| &c.1).copied().collect();
    pool.sort_unstable();
    pool.dedup();
    let rare: Vec<Gram> =
        pool.iter().copied().filter(|g| sets.values().flatten().flatten().filter(|c| c.1.contains(g)).take(9).count() < 9).collect();
    let mut rng = Rng(seed);
    let tip = mem.tip();
    let (mut narrowed, mut some_chunks, mut dead) = (0, 0, 0);
    for round in 0..300 {
        let plan = match round % 2 {
            0 => plan_of(&mut rng, &pool, 2),
            _ => Plan::And((0..1 + rng.below(3)).map(|_| Plan::Gram(rare[rng.below(rare.len())])).collect()),
        };
        let at = if round % 3 == 0 { None } else { Some(1 + rng.below(tip as usize) as u32) };
        let state = &mem.states[at.unwrap_or(tip) as usize - 1];
        let want: BTreeMap<Hash, Vec<std::ops::Range<u64>>> = state
            .values()
            .filter_map(|h| {
                let parts = sets[h].as_ref()?;
                let found: Vec<_> = parts.iter().filter(|c| holds(&plan, &c.1)).map(|c| c.0.clone()).collect();
                (!found.is_empty()).then(|| (*h, if parts.len() > 1 { found } else { Vec::new() }))
            })
            .collect();
        let Some(hits) = matching(index, &plan, at, None)? else {
            assert!(holds(&plan, &BTreeSet::new()) || matches!(plan, Plan::And(_) | Plan::Or(_)), "{plan:?}");
            continue;
        };
        narrowed += 1;
        // The lazy way is the same, and without the life filter only adds documents.
        let lazy: Vec<_> = index.matching_iter(&plan, at, true, None)?.unwrap().collect::<Result<_>>()?;
        assert_eq!(lazy, hits);
        assert!(lazy.is_sorted_by(|a, b| a.doc < b.doc));
        let all: Vec<_> = index.matching_iter(&plan, at, false, None)?.unwrap().collect::<Result<_>>()?;
        assert!(all.is_sorted_by(|a, b| a.doc < b.doc));
        let change = at.unwrap_or(tip);
        let mut alive = Vec::new();
        for hit in &all {
            if index.lives(hit.doc)?.iter().any(|l| l.from <= change && change <= l.to.unwrap_or(tip)) {
                alive.push(hit.clone());
            }
        }
        assert_eq!(alive, hits, "plan {plan:?} at {at:?}");
        dead += all.len() - hits.len();
        let mut got = BTreeMap::new();
        for hit in hits {
            // No ranges of a chunked document: a segment could not narrow it.
            some_chunks += usize::from(!hit.ranges.is_empty());
            got.insert(index.hash(hit.doc)?, hit.ranges);
        }
        assert_eq!(got, want, "plan {plan:?} at {at:?}");
        // With skipping, only more.
        let skip = Some(1 + rng.below(100_000) as u64);
        let Some(hits) = matching(index, &plan, at, skip)? else { continue };
        let mut loose = BTreeMap::new();
        for hit in hits {
            loose.insert(index.hash(hit.doc)?, hit.ranges);
        }
        for (hash, ranges) in &want {
            let found = loose.get(hash).unwrap_or_else(|| panic!("{plan:?} at {at:?} loses a document"));
            assert!(found.is_empty() || ranges.iter().all(|r| found.contains(r)), "{plan:?} at {at:?} loses a chunk");
        }
    }
    assert!(narrowed > 100 && some_chunks > 100 && dead > 100, "{narrowed} {some_chunks} {dead}");
    Ok(())
}

/// Candidates and lives must be what the states of the history say.
fn check(index: &Index, mem: &Memory, seed: u64) -> Result<()> {
    let mut scratch = Scratch::default();
    let sets: HashMap<Hash, Option<BTreeSet<Gram>>> =
        mem.contents.iter().map(|(h, c)| (*h, grams(c, &mut scratch))).collect();
    let mut pool: Vec<Gram> = sets.values().flatten().flatten().copied().collect();
    pool.sort_unstable();
    pool.dedup();
    let mut rng = Rng(seed);
    let tip = mem.tip();
    for round in 0..300 {
        let plan = plan_of(&mut rng, &pool, 2);
        let at = if round % 3 == 0 { None } else { Some(1 + rng.below(tip as usize) as u32) };
        let state = &mem.states[at.unwrap_or(tip) as usize - 1];
        let want: BTreeSet<Hash> =
            state.values().filter(|h| sets[*h].as_ref().is_some_and(|s| holds(&plan, s))).copied().collect();
        let got = candidates(index, &plan, at, None)?;
        let hashes_of = |index: &Index, docs: &[u32]| -> Result<BTreeSet<Hash>> {
            docs.iter().map(|&d| index.hash(d)).collect()
        };
        assert_eq!(hashes_of(index, &got)?, want, "plan {plan:?} at {at:?}");
        assert!(got.is_sorted_by(|a, b| a < b));
        // Skipping common grams may only add candidates.
        assert!(hashes_of(index, &candidates(index, &plan, at, Some(u64::MAX))?)?.is_superset(&want));

        if let Some(&doc) = got.first() {
            let (first, last) = index.run_around(&plan, doc, None)?.expect("a candidate is in a run");
            assert!(first <= doc && doc <= last);
            for d in first..=last {
                assert_eq!(index.root(d)?, index.root(doc)?);
                assert!(sets[&index.hash(d)?].as_ref().is_some_and(|s| holds(&plan, s)));
            }
        }
    }
    // Every life, change by change.
    let mut seen: Vec<BTreeMap<String, Hash>> = vec![BTreeMap::new(); tip as usize];
    for doc in 0..index.doc_count() {
        for life in index.lives(doc)? {
            for n in life.from..=life.to.unwrap_or(tip) {
                assert!(seen[n as usize - 1].insert(life.path.clone(), index.hash(doc)?).is_none());
            }
        }
    }
    assert_eq!(seen, mem.states);
    Ok(())
}

/// Builds up to `cuts[0]` and adds a segment per further cut.
fn stacked(mem: &Memory, dir: &Path, cuts: &[usize]) -> Result<Vec<PathBuf>> {
    let mut paths = vec![dir.join("s0")];
    build(&mem.until(cuts[0]), &paths[0], SMALL)?;
    for (i, &cut) in cuts.iter().enumerate().skip(1) {
        let out = dir.join(format!("s{i}"));
        add(&mem.until(cut), &Index::open(&paths)?, &out, SMALL)?;
        paths.push(out);
    }
    Ok(paths)
}

#[test]
fn one_segment_matches_the_naive_check() -> Result<()> {
    let dir = folder("one");
    let mem = history(7, 120);
    let out = dir.join("all");
    build(&mem, &out, SMALL)?;
    check(&Index::open(&[out])?, &mem, 11)
}

#[test]
fn stacked_and_merged_segments_match() -> Result<()> {
    let dir = folder("stack");
    let mem = history(23, 150);
    let paths = stacked(&mem, &dir, &[60, 61, 90, 120, 150])?;
    check(&Index::open(&paths)?, &mem, 5)?;

    // The last three into one, on top of the first two.
    let part = dir.join("part");
    merge(&Index::open(&paths)?, 2, &part, None)?;
    check(&Index::open(&[&paths[0], &paths[1], &part])?, &mem, 5)?;

    // All of them: the same bytes as building it in one go.
    let (merged, fresh) = (dir.join("merged"), dir.join("fresh"));
    merge(&Index::open(&paths)?, 0, &merged, None)?;
    build(&mem, &fresh, SMALL)?;
    assert!(std::fs::read(&merged)? == std::fs::read(&fresh)?, "merge differs from a rebuild");
    check(&Index::open(&[merged])?, &mem, 5)
}

/// A history from the files each change writes: `None` removes.
fn written(changes: &[Vec<(&str, Option<Vec<u8>>)>]) -> Memory {
    let mut mem = Memory::default();
    let mut state: BTreeMap<String, Hash> = BTreeMap::new();
    for change in changes {
        let mut files = Vec::new();
        for (path, bytes) in change {
            let from = state.get(*path).copied();
            let to = bytes.as_ref().map(|bytes| {
                let hash: Hash = *blake3::hash(bytes).as_bytes();
                mem.contents.insert(hash, bytes.clone());
                (hash, bytes.len() as u64)
            });
            match to {
                Some((h, _)) => state.insert(path.to_string(), h),
                None => state.remove(*path),
            };
            files.push(FileChange { path: path.to_string(), from, to });
        }
        mem.changes.push(files);
        mem.states.push(state.clone());
    }
    mem
}

/// Versions are extracted against the one before: each must still get the grams of its whole content, no more
/// and no less.
#[test]
fn versions_give_the_grams_of_each_content_whole() -> Result<()> {
    let some = |text: &str| Some(text.as_bytes().to_vec());
    // Over 128 KB, so cut in chunks, each with its own strand.
    let big = |edit: &dyn Fn(&mut Vec<String>)| {
        let mut rng = Rng(3);
        let mut lines: Vec<String> = (0..12_000).map(|_| line(&mut rng)).collect();
        edit(&mut lines);
        Some(lines.join("\n").into_bytes())
    };
    let first = "one AAAAA_1\n\n}\n}\nqueue of 0123456789abcdef\r\nkept line\nleaves 42\n}\n";
    let mem = written(&[
        vec![("a", some(first)), ("big", big(&|_| {}))],
        // Lines repeated, one that leaves, a lone `\r`, one copy less of a line with more.
        vec![("a", some("one AAAAA_1\n}\nqueue of 0123456789abcdef\r\nkept line\nlone 7\rcr\n}\nnew aeiouaei\n"))],
        vec![("a", some("")), ("big", big(&|l| l.insert(6_000, "zyzzyva 9999999999".into())))],
        // The lines come back.
        vec![("a", some(first)), ("big", big(&|l| drop(l.drain(..5_000))))],
        vec![("a", some("kept line\n\0binary")), ("big", big(&|l| l.push("last KELVIN_K".into())))],
        vec![("a", some("kept line\nafter the binary\n")), ("big", some("small now\nkept line\n"))],
        vec![("a", None), ("big", big(&|_| {})), ("other", some("kept line\nalone 1\n"))],
        vec![("big", big(&|l| l.swap(10, 11_000)))],
    ]);
    // Two children of one version: a second lineage branch.
    let mut mem = mem;
    for text in ["one AAAAA_1\nbranch ABCDEFGHIJ\n}\n", "branch ABCDEFGHIJ\n}\nqueue\n"] {
        let from = Some(*blake3::hash(first.as_bytes()).as_bytes());
        let hash: Hash = *blake3::hash(text.as_bytes()).as_bytes();
        mem.contents.insert(hash, text.into());
        let mut state = mem.states.last().unwrap().clone();
        state.insert(format!("branch{}", mem.changes.len()), hash);
        mem.changes.push(vec![FileChange { path: format!("branch{}", mem.changes.len()), from, to: Some((hash, text.len() as u64)) }]);
        mem.states.push(state);
    }
    let dir = folder("versions");
    build(&mem, &dir.join("all"), SMALL)?;
    let index = Index::open(&[dir.join("all")])?;

    let mut scratch = Scratch::default();
    let mut want: BTreeMap<Gram, BTreeSet<(Hash, usize)>> = BTreeMap::new();
    let mut found: BTreeMap<Gram, BTreeSet<(Hash, usize)>> = BTreeMap::new();
    let mut parts = HashMap::new();
    for (hash, content) in &mem.contents {
        if is_text(content) {
            let ranges = chunks(content);
            for (k, r) in ranges.iter().enumerate() {
                for gram in grams(&content[r.clone()], &mut scratch).unwrap() {
                    want.entry(gram).or_default().insert((*hash, k));
                }
            }
            parts.insert(*hash, ranges);
        }
    }
    assert!(parts.values().any(|p| p.len() > 2));
    for &gram in want.keys() {
        let hits = index.matching_iter(&Plan::Gram(gram), None, false, None)?.unwrap();
        for hit in hits {
            let hit = hit?;
            let hash = index.hash(hit.doc)?;
            let ks: Vec<usize> = match hit.ranges.as_slice() {
                [] => vec![0],
                ranges => ranges.iter().map(|r| parts[&hash].iter().position(|p| p.start as u64 == r.start).unwrap()).collect(),
            };
            found.entry(gram).or_default().extend(ks.into_iter().map(|k| (hash, k)));
        }
    }
    // A gram left over would be of some line, so among these.
    assert!(found == want);
    Ok(())
}

#[test]
fn chunks_cover_the_content_and_stay_where_it_did_not_change() {
    let mem = big_history(5, 4);
    let text = mem.contents.values().max_by_key(|c| c.len()).unwrap();
    let cut = chunks(text);
    assert!(cut.len() > 2);
    assert_eq!(cut.first().map(|r| r.start), Some(0));
    assert_eq!(cut.last().map(|r| r.end), Some(text.len()));
    for pair in cut.windows(2) {
        assert!(pair[0].end == pair[1].start && text[pair[0].end - 1] == b'\n');
    }
    assert!(cut.iter().all(|r| r.len() <= 128 << 10));
    // A line put at the start moves no cut far from it.
    let mut edited = b"one line more\n".to_vec();
    edited.extend_from_slice(text);
    let parts: BTreeSet<&[u8]> = chunks(&edited).into_iter().map(|r| &edited[r]).collect();
    assert!(cut.iter().filter(|r| !parts.contains(&text[(*r).clone()])).count() <= 1);
    assert_eq!(chunks(&text[..100 << 10]).len(), 1);
}

#[test]
fn big_files_match_by_chunk_stacked_and_merged() -> Result<()> {
    let dir = folder("big");
    let mem = big_history(29, 60);
    let paths = stacked(&mem, &dir, &[25, 26, 40, 60])?;
    let index = Index::open(&paths)?;
    check(&index, &mem, 3)?;
    check_matching(&index, &mem, 4)?;
    let (merged, fresh) = (dir.join("merged"), dir.join("fresh"));
    merge(&Index::open(&paths)?, 0, &merged, None)?;
    build(&mem, &fresh, BuildOptions { threads: 1, ..SMALL })?;
    assert!(std::fs::read(&merged)? == std::fs::read(&fresh)?, "merge differs from a rebuild");
    let index = Index::open(&[fresh])?;
    check(&index, &mem, 3)?;
    check_matching(&index, &mem, 4)?;
    let part = dir.join("part");
    merge(&Index::open(&paths)?, 1, &part, None)?;
    check_matching(&Index::open(&[&paths[0], &part])?, &mem, 6)
}

#[test]
fn same_bytes_with_any_number_of_threads() -> Result<()> {
    let dir = folder("threads");
    let mem = history(31, 200);
    let mut outputs = Vec::new();
    for (i, threads) in [1, 3, 3, 8].into_iter().enumerate() {
        let out = dir.join(format!("t{i}"));
        build(&mem, &out, BuildOptions { threads, ..SMALL })?;
        outputs.push(std::fs::read(out)?);
    }
    assert!(outputs.iter().all(|o| *o == outputs[0]));
    assert_eq!(std::fs::read_dir(&dir)?.count(), 4, "temporary files left behind");
    Ok(())
}

#[test]
fn cut_or_damaged_files_are_errors() -> Result<()> {
    damage("damage", history(41, 150), &[120, 150])?;
    damage("damage-big", big_history(43, 12), &[8, 12])
}

fn damage(name: &str, mem: Memory, cuts: &[usize]) -> Result<()> {
    let dir = folder(name);
    let paths = stacked(&mem, &dir, cuts)?;
    let plans: Vec<Plan> = {
        let mut scratch = Scratch::default();
        let text = mem.contents.values().find(|c| is_text(c)).unwrap();
        grams(text, &mut scratch).unwrap().into_iter().map(Plan::Gram).chain([Plan::All]).collect()
    };
    let at = Some(cuts[0] as u32 - 1);
    let ask = |index: &Index| -> Result<Vec<_>> {
        plans.iter().map(|p| Ok((candidates(index, p, at, Some(SKIP))?, matching(index, p, at, Some(SKIP))?))).collect()
    };
    let good = ask(&Index::open(&paths)?)?;
    let mut rng = Rng(3);
    for (which, path) in paths.iter().enumerate() {
        let bytes = std::fs::read(path)?;
        let bad = dir.join("bad");
        let mut files = paths.clone();
        files[which] = bad.clone();
        let cuts = [0, 1, 31, 32, 100, bytes.len() / 2, bytes.len() - 1];
        for cut in cuts {
            std::fs::write(&bad, &bytes[..cut])?;
            assert!(Index::open(&files).is_err(), "cut at {cut}");
        }
        for round in 0..300 {
            let mut copy = bytes.clone();
            // The start, the end and anywhere.
            let at = match round % 3 {
                0 => rng.below(200),
                1 => copy.len() - 1 - rng.below(200),
                _ => rng.below(copy.len()),
            };
            copy[at] ^= 1 << rng.below(8);
            std::fs::write(&bad, &copy)?;
            let Ok(index) = Index::open(&files) else { continue };
            assert!(index.verify().is_err(), "byte {at} of {} not noticed", bytes.len());
            // A query may not reach the damage, but it never answers something else.
            if let Ok(answer) = ask(&index) {
                assert_eq!(answer, good, "byte {at}");
            }
        }
    }
    Ok(())
}

/// Stands for a parser: "a word after `fn`" is a definition, in `.txt` files.
struct Fns(u32);

fn defined(content: &[u8]) -> BTreeSet<String> {
    let text = String::from_utf8_lossy(content).into_owned();
    let words: Vec<&str> = text.split_whitespace().collect();
    words.windows(2).filter(|w| w[0] == "fn").map(|w| w[1].to_owned()).collect()
}

impl Definitions for Fns {
    fn version(&self) -> u32 {
        self.0
    }
    fn worker(&self) -> Box<dyn FnMut(&str, &[u8], &mut Vec<Place>) -> Result<()> + '_> {
        Box::new(|path, content, out| {
            assert!(path.ends_with(".txt"));
            out.extend(fn_places(content));
            Ok(())
        })
    }
}

/// Where the words that follow `fn` are, last first and twice: any order and repeats are kept.
fn fn_places(content: &[u8]) -> Vec<Place> {
    let (mut out, mut at, mut line, mut after_fn) = (Vec::new(), 0u32, 1u32, false);
    for word in content.split(u8::is_ascii_whitespace) {
        if !word.is_empty() {
            if after_fn {
                out.push(Place { at, len: word.len() as u32, first_line: line, last_line: line + 2, kind: 7 });
            }
            after_fn = word == b"fn";
        }
        at += word.len() as u32;
        line += u32::from(content.get(at as usize) == Some(&b'\n'));
        at += 1;
    }
    out.iter().rev().chain(&out).copied().collect()
}

/// Every analysed document has the places of its content, and the others none.
fn check_places(index: &Index, mem: &Memory) -> Result<()> {
    let mut left = 0;
    for doc in 0..index.doc_count() {
        let content = &mem.contents[&index.hash(doc)?];
        match index.places(doc)? {
            Some(got) if !is_text(content) => assert_eq!(got, []),
            Some(got) => assert_eq!(got, fn_places(content), "doc {doc}"),
            None => left += 1,
        }
    }
    assert_eq!(left, index.definitions_left()?);
    Ok(())
}

#[test]
fn damaged_places_are_errors() -> Result<()> {
    let dir = folder("places");
    let mem = history(59, 150);
    let one = Fns(1);
    let path = dir.join("s");
    build(&mem, &path, BuildOptions { definitions: Some(&one), definitions_history: true, ..SMALL })?;
    let all = |index: &Index| (0..index.doc_count()).map(|d| index.places(d)).collect::<Result<Vec<_>>>();
    let good = all(&Index::open(&[&path])?)?;
    let bytes = std::fs::read(&path)?;
    let mut rng = Rng(5);
    let mut noticed = 0;
    for _ in 0..600 {
        let mut copy = bytes.clone();
        let at = rng.below(copy.len());
        copy[at] ^= 1 << rng.below(8);
        std::fs::write(&path, &copy)?;
        let Ok(index) = Index::open(&[&path]) else { continue };
        match all(&index) {
            Ok(places) => assert_eq!(places, good, "byte {at}"),
            Err(e) => {
                assert!(e.is::<Damaged>(), "byte {at}: {e:#}");
                noticed += 1;
            }
        }
    }
    assert!(noticed > 0);
    Ok(())
}

#[test]
fn definitions_are_terms_like_any_other() -> Result<()> {
    let dir = folder("defs");
    let mem = history(53, 150);
    let with = |d| BuildOptions { definitions: Some(d), definitions_history: true, ..SMALL };
    let (one, two) = (Fns(1), Fns(2));
    let paths = [dir.join("s0"), dir.join("s1")];
    build(&mem.until(90), &paths[0], with(&one))?;
    let base = Index::open(&paths[..1])?;
    assert!(add(&mem, &base, &paths[1], with(&two)).is_err());
    add(&mem, &base, &paths[1], with(&one))?;
    let (merged, fresh) = (dir.join("merged"), dir.join("fresh"));
    merge(&Index::open(&paths)?, 0, &merged, None)?;
    build(&mem, &fresh, with(&one))?;
    assert!(std::fs::read(&merged)? == std::fs::read(&fresh)?, "merge differs from a rebuild");
    let single = dir.join("single");
    build(&mem, &single, BuildOptions { threads: 1, ..with(&one) })?;
    assert!(std::fs::read(&single)? == std::fs::read(&fresh)?);

    for index in [Index::open(&paths)?, Index::open(&[&merged])?] {
        assert_eq!(index.definitions(), Some(1));
        check_places(&index, &mem)?;
        for word in WORDS {
            for at in [40, 90, 150] {
                let want: BTreeSet<Hash> = mem.states[at - 1]
                    .values()
                    .filter(|h| is_text(&mem.contents[*h]) && defined(&mem.contents[*h]).contains(word))
                    .copied()
                    .collect();
                let plan = Plan::Gram(definition_term(word.as_bytes()));
                let got = candidates(&index, &plan, Some(at as u32), Some(SKIP))?;
                assert_eq!(got.iter().map(|&d| index.hash(d)).collect::<Result<BTreeSet<_>>>()?, want, "{word} @{at}");
            }
        }
    }
    let without = dir.join("without");
    build(&mem, &without, SMALL)?;
    assert!(candidates(&Index::open(&[without])?, &Plan::Gram(definition_term(b"alpha")), None, Some(SKIP)).is_err());
    Ok(())
}

/// Documents that really define `word` among what was at `at`.
fn truly_defining(mem: &Memory, word: &str, at: usize) -> BTreeSet<Hash> {
    mem.states[at - 1]
        .values()
        .filter(|h| is_text(&mem.contents[*h]) && defined(&mem.contents[*h]).contains(word))
        .copied()
        .collect()
}

/// `defining` only holds true ones, and with what is left to check nothing is missing.
fn check_definitions(index: &Index, mem: &Memory) -> Result<usize> {
    let tip = mem.changes.len();
    let mut unchecked = 0;
    for word in WORDS.iter().chain(&["v1", "nothing"]) {
        for at in [1, tip / 2, tip] {
            let got = index.definition_candidates(word.as_bytes(), Some(at as u32), Some(SKIP))?;
            let hashes = |docs: &[u32]| docs.iter().map(|&d| index.hash(d)).collect::<Result<BTreeSet<_>>>();
            let (sure, maybe) = (hashes(&got.defining)?, hashes(&got.unchecked)?);
            let want = truly_defining(mem, word, at);
            assert!(sure.is_subset(&want), "{word} @{at}: says too much");
            assert!(sure.is_disjoint(&maybe));
            let checked: BTreeSet<Hash> =
                maybe.iter().filter(|h| defined(&mem.contents[*h]).contains(*word)).copied().collect();
            assert_eq!(sure.union(&checked).copied().collect::<BTreeSet<_>>(), want, "{word} @{at}: misses one");
            unchecked += got.unchecked.len();
        }
    }
    Ok(unchecked)
}

#[test]
fn definitions_added_later_end_the_same() -> Result<()> {
    let dir = folder("later");
    let mem = history(67, 150);
    let one = Fns(1);
    let with = BuildOptions { definitions: Some(&one), definitions_history: true, ..SMALL };
    let whole = BuildOptions { definitions_history: true, ..SMALL };
    let paths = stacked(&mem, &dir, &[90, 120, 150])?;
    let mut rng = Rng(9);
    let mut calls = 0;
    loop {
        let index = Index::open(&paths)?;
        check_places(&index, &mem)?;
        let unchecked = check_definitions(&index, &mem)?;
        let left = index.definitions_left()?;
        if left > 0 && calls > 0 {
            assert!(unchecked > 0);
            assert!(candidates(&index, &Plan::Gram(definition_term(b"alpha")), None, Some(SKIP)).is_err());
        }
        if left == 0 && index.definitions().is_some() {
            assert_eq!(unchecked, 0);
            break;
        }
        // Some calls stop at the documents, some at the time (which still does one).
        let budget = match calls % 3 {
            0 => Budget { docs: 1 + rng.below(20), time: std::time::Duration::ZERO },
            _ => Budget { docs: 1 + rng.below(40), ..Budget::default() },
        };
        let done = add_definitions(&mem, &index, &one, whole, budget)?;
        assert!(done.done >= 1 && done.left == left - done.done);
        if calls == 1 {
            // What is at the tip goes first.
            let index = Index::open(&paths)?;
            let found = index.definition_candidates(b"alpha", None, Some(SKIP))?;
            assert!(done.left_at_tip == 0 || found.unchecked.len() as u32 <= done.left_at_tip);
        }
        calls += 1;
    }
    assert!(calls > 4, "{calls}");
    // Segment by segment they are what building them with definitions gives, and so is their merge.
    let other = folder("later-direct");
    build(&mem.until(90), &other.join("s0"), with)?;
    add(&mem.until(120), &Index::open(&[other.join("s0")])?, &other.join("s1"), with)?;
    add(&mem.until(150), &Index::open(&[other.join("s0"), other.join("s1")])?, &other.join("s2"), with)?;
    for name in ["s0", "s1", "s2"] {
        assert!(std::fs::read(dir.join(name))? == std::fs::read(other.join(name))?, "{name} differs");
    }
    merge(&Index::open(&paths)?, 0, &dir.join("merged"), None)?;
    build(&mem, &dir.join("fresh"), with)?;
    assert!(std::fs::read(dir.join("merged"))? == std::fs::read(dir.join("fresh"))?);
    Ok(())
}

#[test]
fn a_merge_keeps_partial_coverage() -> Result<()> {
    let dir = folder("partial");
    let mem = history(71, 150);
    let one = Fns(1);
    build(&mem.until(100), &dir.join("0.seg"), SMALL)?;
    let budget = Budget { docs: 30, ..Budget::default() };
    let whole = BuildOptions { definitions_history: true, ..SMALL };
    let paths = [dir.join("0.seg"), dir.join("1.seg")];
    add_definitions(&mem, &Index::open(&paths[..1])?, &one, whole, budget)?;
    let with = BuildOptions { definitions: Some(&one), ..SMALL };
    add(&mem, &Index::open(&paths[..1])?, &paths[1], with)?;
    let before = Index::open(&paths)?.definitions_left()?;
    merge(&Index::open(&paths)?, 0, &dir.join("2.seg"), None)?;
    let index = Index::open(&[dir.join("2.seg")])?;
    assert_eq!(index.definitions_left()?, before);
    assert!(check_definitions(&index, &mem)? > 0);
    Ok(())
}

/// The contents at the tip that still have no definitions.
fn unchecked_at_tip(index: &Index) -> Result<usize> {
    Ok(index.definition_candidates(b"", None, Some(SKIP))?.unchecked.len())
}

#[test]
fn by_default_only_the_tip_and_what_comes_after() -> Result<()> {
    let dir = folder("tip-only");
    let mem = history(83, 150);
    let one = Fns(1);
    let with = BuildOptions { definitions: Some(&one), ..SMALL };
    let built = dir.join("built.seg");
    build(&mem.until(100), &built, with)?;
    let index = Index::open(&[&built])?;
    let left = index.definitions_left()?;
    assert!(left > 0 && unchecked_at_tip(&index)? == 0);
    assert!(candidates(&index, &Plan::Gram(definition_term(b"alpha")), None, Some(SKIP)).is_err());
    assert!(check_definitions(&index, &mem.until(100))? > 0, "old contents are left to the caller");

    // The same, later and in pieces.
    let later = folder("tip-only-later").join("built.seg");
    build(&mem.until(100), &later, SMALL)?;
    loop {
        let budget = Budget { docs: 7, ..Budget::default() };
        let done = add_definitions(&mem, &Index::open(&[&later])?, &one, SMALL, budget)?;
        assert_eq!(done.left, done.left_at_tip);
        if done.left == 0 {
            break;
        }
    }
    assert!(std::fs::read(&later)? == std::fs::read(&built)?);

    // What enters afterwards gets them on the way in.
    let next = dir.join("next.seg");
    add(&mem, &index, &next, with)?;
    let index = Index::open(&[&built, &next])?;
    assert_eq!(index.definitions_left()?, left);
    check_definitions(&index, &mem)?;
    // Only an old content that came back to the tip lacks them, until the next `add_definitions`.
    let below = Index::open(&[&built])?.doc_count();
    let back = index.definition_candidates(b"", None, Some(SKIP))?.unchecked;
    assert!(!back.is_empty() && back.iter().all(|&d| d < below));
    add_definitions(&mem, &index, &one, SMALL, Budget::default())?;
    let index = Index::open(&[&built, &next])?;
    assert_eq!(unchecked_at_tip(&index)?, 0);
    check_definitions(&index, &mem)?;
    let left = index.definitions_left()?;
    assert!(left > 0);

    // And the past, if asked for, completes it.
    let whole = BuildOptions { definitions_history: true, ..SMALL };
    assert_eq!(add_definitions(&mem, &index, &one, whole, Budget::default())?.left, 0);
    assert_eq!(Index::open(&[&built, &next])?.definitions_left()?, 0);
    Ok(())
}
