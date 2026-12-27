//! A project with hidden files answers exactly like one that never had them. Each test fails if the
//! line marked PERMISSIONS in `search.rs` is removed.

mod common;

use common::{Failing, Project, ask};
use std::collections::HashSet;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use find_engine::{Answer, Cut, Engine, File, Limits, Query, Target, Total};
use find_source::Hash;

const SECRET: &str = "m/secret/";

fn hides(path: &str) -> bool {
    path.starts_with(SECRET)
}

fn text(s: &str) -> Option<Vec<u8>> {
    Some(s.as_bytes().to_vec())
}

/// The history; change numbers are the same with and without the hidden files.
fn history() -> Vec<Vec<(String, Option<Vec<u8>>)>> {
    let long = format!("{}needle{}\n", "x".repeat(3000), "y".repeat(3000));
    let hidden_big = "fn needle() { secret() }\n".repeat(500);
    let odd = "fn odd_needle() {}\n";
    let e = |p: &str, c: Option<Vec<u8>>| (p.to_string(), c);
    let mut first = vec![
        e("a/one.rs", text("fn needle() {\n    1\n}\nfn needle_two() {}\n")),
        e("m/secret/key.rs", text(&hidden_big)),
        e("m/secret/dup.txt", text("needle shared\n")),
        e("z/dup.txt", text("needle shared\n")),
        e("m/secret/moves.rs", text("fn needle_moves() {}\n")),
        e("z/leaves.rs", text("fn needle_leaves() {}\n")),
        e("m/secret/odd.txt", text(odd)),
        e("z/zebra.txt", text("a zebra here\n")),
        e("m/secret/blob.bin", text("needle\0needle\n")),
    ];
    // A gram of nearly every content, unless the hidden ones are not counted.
    for i in 0..60 {
        first.push(e(&format!("m/secret/z{i:02}.txt"), text(&format!("zebra number {i}\n"))));
    }
    vec![
        first,
        vec![
            e("a/long.txt", text(&long)),
            e("m/secret/long.txt", text(&format!("hidden {long}"))),
            e("a/odd.rs", text(odd)),
            e("a/def.go", text("package a\n\n// Needle does it.\nfunc Needle() int {\n\treturn 1\n}\n")),
        ],
        vec![
            e("a/one.rs", text("fn needle() {\n    2\n}\nfn needle_two() {}\n// needle\n")),
            e("m/secret/key.rs", text(&hidden_big.repeat(2))),
        ],
        // Renames out of the hidden folder and into it.
        vec![
            e("m/secret/moves.rs", None),
            e("n/moves.rs", text("fn needle_moves() {}\n")),
            e("z/leaves.rs", None),
            e("m/secret/leaves.rs", text("fn needle_leaves() {}\n")),
        ],
        // Changes the index will not have.
        vec![
            e("a/new.rs", text("fn needle_new() {}\n")),
            e("m/secret/new.rs", text("fn needle_new_secret() {}\n")),
        ],
        vec![
            e("m/secret/dup2.txt", text("another needle\n")),
            e("z/dup2.txt", text("another needle\n")),
            e("z/dup.txt", text("needle shared, changed\n")),
        ],
    ]
}

struct Pair {
    full: Engine<Failing>,
    clean: Engine<Failing>,
    projects: (Project, Project),
    /// What `full` asked ahead.
    asked: Arc<Mutex<HashSet<Hash>>>,
}

/// Every content that is only at hidden paths.
fn only_hidden() -> HashSet<Hash> {
    let visible: HashSet<Vec<u8>> =
        history().into_iter().flatten().filter(|(p, _)| !hides(p)).filter_map(|(_, c)| c).collect();
    let hidden = history().into_iter().flatten().filter_map(|(_, c)| c).filter(|c| !visible.contains(c));
    hidden.map(|c| *blake3::hash(&c).as_bytes()).collect()
}

/// The same project twice, with and without the hidden files, indexed after change `indexed`.
fn pair(indexed: u32, bad: bool) -> Pair {
    let build = |secrets: bool| {
        let mut project = Project::new();
        let mut index = None;
        for (i, change) in history().into_iter().enumerate() {
            let mut edits: Vec<(&str, Option<Vec<u8>>)> = change
                .iter()
                .filter(|(p, _)| secrets || !hides(p))
                .map(|(p, c)| (p.as_str(), c.clone()))
                .collect();
            // So that no change is empty; binary, so that it shows in no answer.
            edits.push(("filler", Some(format!("{i}\0").into_bytes())));
            project.land(&edits);
            if project.tip() == indexed {
                index = Some(project.index());
            }
        }
        (project, index.unwrap())
    };
    let (full, full_index) = build(true);
    let (clean, clean_index) = build(false);
    let mut source = full.source();
    if bad {
        source.bad = only_hidden();
    }
    let asked = source.asked.clone();
    Pair {
        full: Engine::new(full_index, source).unwrap(),
        clean: Engine::new(clean_index, clean.source()).unwrap(),
        projects: (full, clean),
        asked,
    }
}

impl Pair {
    /// The same projects, without an index.
    fn direct(&self) -> Pair {
        Pair {
            full: Engine::direct(self.projects.0.source()),
            clean: Engine::direct(self.projects.1.source()),
            projects: (Project::new(), Project::new()),
            asked: Default::default(),
        }
    }

    /// The answer of both, which must be the same.
    fn same(&self, query: &Query, limits: &Limits) -> Answer {
        let got = ask(&self.full, query, limits, Some(&hides)).unwrap();
        // Restricted too, though nothing is there to hide: both read the index alike.
        let want = ask(&self.clean, query, limits, Some(&|_| false)).unwrap();
        assert_eq!(got, want, "{query:?} {limits:?}");
        got
    }

    /// Every page.
    fn pages(&self, query: &Query, limits: &Limits) -> Vec<Answer> {
        let mut query = query.clone();
        let mut pages = Vec::new();
        loop {
            let answer = self.same(&query, limits);
            let next = answer.next.clone();
            assert!(next.is_none() || next != query.after, "no progress: {query:?}");
            pages.push(answer);
            assert!(pages.len() < 200);
            match next {
                Some(next) => query.after = Some(next),
                None => return pages,
            }
        }
    }
}

fn query(pattern: &str) -> Query {
    Query {
        pattern: pattern.to_string(),
        ..Query::default()
    }
}

fn definitions(pattern: &str) -> Query {
    Query {
        kind: Target::Definitions,
        ..query(pattern)
    }
}

fn paths(answer: &Answer) -> Vec<&str> {
    answer.files.iter().map(|f| f.path.as_str()).collect()
}

/// Indexed at the tip, and two changes behind.
const INDEXED: [u32; 2] = [6, 4];

#[test]
fn nothing_hidden_is_asked_ahead() {
    let pair = pair(6, false);
    pair.same(&query("needle"), &Limits::default());
    let asked = pair.asked.lock().unwrap();
    assert!(!asked.is_empty() && asked.is_disjoint(&only_hidden()));
}

#[test]
fn text_and_regex() {
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        let answer = pair.same(&query("needle"), &Limits::default());
        assert!(paths(&answer).contains(&"a/one.rs") && paths(&answer).contains(&"z/dup2.txt"));
        for q in [
            query("zebra"),
            query("secret"),
            Query { regex: true, ..query(r"needle_\w+\(") },
            Query { regex: true, ..query(".") },
            Query { word: true, case: true, ..query("needle") },
            Query { include: vec!["*.rs".into()], ..query("needle") },
        ] {
            pair.same(&q, &Limits::default());
            pair.same(&q, &Limits { context: 2, ..Limits::default() });
        }
    }
}

#[test]
fn a_reader_of_everything_sees_the_hidden_files() {
    let pair = pair(6, false);
    let answer = ask(&pair.full, &query("needle"), &Limits::default(), None).unwrap();
    assert!(paths(&answer).contains(&"m/secret/key.rs"));
}

#[test]
fn definitions_exact_and_prefix() {
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        for name in ["needle", "needle_", "odd_needle", "Needle", "needle_new_secret"] {
            for (word, case) in [(true, true), (false, false), (true, false)] {
                pair.same(&Query { word, case, ..definitions(name) }, &Limits::default());
            }
        }
        // First seen in a hidden file of another language: still found in the visible one.
        let answer = pair.same(&Query { word: true, case: true, ..definitions("odd_needle") }, &Limits::default());
        assert_eq!(paths(&answer), ["a/odd.rs"]);
    }
}

#[test]
fn an_old_change() {
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        for at in 1..=6 {
            pair.same(&Query { at: Some(at), ..query("needle") }, &Limits::default());
            pair.same(&Query { at: Some(at), ..definitions("needle") }, &Limits::default());
        }
    }
}

#[test]
fn renames_across_the_hidden_folder() {
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        let answer = pair.same(&query("needle_moves"), &Limits::default());
        assert_eq!(paths(&answer), ["n/moves.rs"]);
        assert_eq!(answer.files[0].tx, Some(4));
        assert!(pair.same(&Query { at: Some(3), ..query("needle_moves") }, &Limits::default()).files.is_empty());
        assert!(pair.same(&query("needle_leaves"), &Limits::default()).files.is_empty());
        assert_eq!(paths(&pair.same(&Query { at: Some(3), ..query("needle_leaves") }, &Limits::default())), ["z/leaves.rs"]);
    }
}

#[test]
fn a_content_hidden_in_one_path_and_visible_in_another() {
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        let answer = pair.same(&Query { at: Some(5), ..query("needle shared") }, &Limits::default());
        assert_eq!(paths(&answer), ["z/dup.txt"]);
        assert_eq!(paths(&pair.same(&query("another needle"), &Limits::default())), ["z/dup2.txt"]);
    }
}

/// Every cap just where hidden files would use it up.
#[test]
fn tight_caps() {
    let d = Limits::default;
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        let mut seen = Vec::new();
        for limits in [
            Limits { max_files: 2, ..d() },
            Limits { max_lines: 3, ..d() },
            Limits { per_file: 1, ..d() },
            Limits { max_bytes: 1500, ..d() },
            Limits { max_read_bytes: 100, ..d() },
            Limits { max_read_bytes: 6500, ..d() },
        ] {
            for q in [query("needle"), query("zebra"), definitions("needle")] {
                seen.extend(pair.same(&q, &limits).cut);
            }
        }
        for cut in [Cut::Files, Cut::Lines, Cut::Bytes, Cut::Read] {
            assert!(seen.contains(&cut), "{cut:?}");
        }
    }
}

#[test]
fn pages_with_after() {
    let d = Limits::default;
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        for limits in [
            Limits { max_files: 1, ..d() },
            Limits { max_lines: 2, ..d() },
            Limits { max_read_bytes: 1, ..d() },
        ] {
            for q in [query("needle"), query("zebra"), definitions("needle")] {
                pair.pages(&q, &limits);
            }
        }
        // An `after` that names a hidden path is just a place in the order.
        pair.same(&Query { after: Some("m/secret/key.rs".into()), ..query("needle") }, &d());
        let all = pair.pages(&query("needle"), &Limits { max_files: 1, ..d() });
        let whole = pair.same(&query("needle"), &d());
        assert_eq!(all.iter().flat_map(paths).collect::<Vec<_>>(), paths(&whole));
    }
}

#[test]
fn a_hidden_content_that_cannot_be_read() {
    for indexed in INDEXED {
        let pair = pair(indexed, true);
        for at in 1..=6 {
            for q in [query("needle"), query("zebra"), definitions("needle")] {
                pair.same(&Query { at: Some(at), ..q }, &Limits::default());
            }
        }
    }
}

#[test]
fn paths_all_and_none() {
    let asked: Vec<String> = ["m/secret/key.rs", "m/secret/dup.txt", "z/dup.txt", "a/one.rs", "no/such"]
        .map(String::from)
        .to_vec();
    let text = |t: &str| vec![t.to_string()];
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        let listed = Query { paths: asked.clone(), ..query("needle") };
        assert_eq!(paths(&pair.same(&listed, &Limits::default())), ["a/one.rs", "z/dup.txt"]);
        for q in [
            listed,
            Query { all: text("secret"), ..query("needle") },
            Query { all: text("SHARED"), ..query("needle") },
            Query { none: text("Secret"), ..query("needle") },
            Query { paths: asked.clone(), all: text("fn "), ..definitions("needle") },
        ] {
            for limits in [
                Limits::default(),
                Limits { max_files: 1, ..Limits::default() },
                Limits { max_read_bytes: 100, ..Limits::default() },
            ] {
                pair.pages(&q, &limits);
            }
        }
    }
}

fn no_changes(files: Vec<File>) -> Vec<File> {
    files.into_iter().map(|f| File { tx: None, ..f }).collect()
}

/// The same pages with an index or without one, but for the last changes, not told without one, and `next`: without
/// it, more files are looked at.
#[test]
fn without_an_index() {
    let d = Limits::default;
    for indexed in INDEXED {
        let pair = pair(indexed, false);
        // Its projects stay with `pair`.
        let direct = pair.direct();
        for q in [
            query("needle"),
            Query { at: Some(3), ..query("needle") },
            Query { regex: true, ..query(r"needle_\w+\(") },
            Query { include: vec!["*.rs".into()], ..query("needle") },
            Query { all: vec!["SHARED".into()], ..query("needle") },
            definitions("needle"),
            Query { word: true, case: true, at: Some(4), ..definitions("needle_moves") },
        ] {
            for limits in [d(), Limits { max_files: 1, ..d() }, Limits { max_lines: 2, per_file: 1, context: 1, ..d() }] {
                let shown = |pair: &Pair| {
                    let pages = pair.pages(&q, &limits).into_iter();
                    pages.map(|a| (no_changes(a.files), a.cut)).collect::<Vec<_>>()
                };
                assert_eq!(shown(&direct), shown(&pair), "{q:?} {limits:?}");
            }
            // Where the read budget cuts depends on the index, not what the pages add up to.
            let pages = direct.pages(&q, &Limits { max_read_bytes: 100, ..d() });
            let files: Vec<_> = pages.into_iter().flat_map(|a| a.files).collect();
            assert_eq!(files, no_changes(pair.same(&q, &d()).files), "{q:?}");
        }
    }
}

#[test]
fn another_trunk() {
    let mut project = Project::new();
    project.land(&[
        ("a.txt", text("needle one\n")),
        ("b.txt", text("needle old\n")),
        ("m/secret/key.txt", text("needle hidden\n")),
    ]);
    project.land(&[("c.txt", text("needle three\n"))]);
    let index = project.index();
    let mut trunk = project.branch("other");
    trunk.land(&[("b.txt", text("needle new\n")), ("d.txt", text("needle four\n"))]);
    project.land(&[("a.txt", text("needle of principal\n"))]);
    let foreign = Engine::foreign(index, trunk.source());
    let direct = Engine::direct(trunk.source());
    let seen = |engine: &Engine<Failing>, at: Option<u32>| {
        let answer = ask(engine, &Query { at, ..query("needle") }, &Limits::default(), Some(&hides)).unwrap();
        let files = answer.files.into_iter();
        files.map(|f| (f.path, f.tx, f.lines[0].text.clone())).collect::<Vec<_>>()
    };
    let file = |path: &str, line: &str| (path.to_string(), None, line.to_string());
    let tip = [
        file("a.txt", "needle one"),
        file("b.txt", "needle new"),
        file("c.txt", "needle three"),
        file("d.txt", "needle four"),
    ];
    assert_eq!(seen(&foreign, None), tip);
    assert_eq!(seen(&direct, None), tip);
    assert_eq!(seen(&foreign, Some(1)), seen(&direct, Some(1)));
    assert_eq!(seen(&foreign, Some(1))[1], file("b.txt", "needle old"));
    // Out of time before looking at anything: partial, from the start.
    let none = Limits { deadline: Duration::ZERO, ..Limits::default() };
    let answer = ask(&direct, &query("needle"), &none, None).unwrap();
    assert_eq!((answer.files.len(), answer.cut, answer.next), (0, Some(Cut::Time), Some(String::new())));
}

/// A file with more lines than are sent says how many it has.
#[test]
fn totals_of_a_long_file() {
    let mut project = Project::new();
    project.land(&[("long.txt", text(&"needle needle\nother\n".repeat(700)))]);
    let index = project.index();
    let limits = Limits { per_file: 500, max_lines: 1000, totals: true, ..Limits::default() };
    for engine in [Engine::new(index, project.source()).unwrap(), Engine::direct(project.source())] {
        let file = ask(&engine, &query("needle"), &limits, None).unwrap().files.remove(0);
        assert_eq!((file.lines.len(), file.more), (500, true));
        assert_eq!(file.total, Some(Total { lines: 700, matches: 1400 }));
        // Cut by the page too: still the whole file.
        let cut = ask(&engine, &query("needle"), &Limits { max_lines: 3, ..limits }, None).unwrap().files.remove(0);
        assert_eq!((cut.lines.len(), cut.total), (3, file.total));
    }
}

#[test]
fn an_error_names_nothing() {
    let mut project = Project::new();
    project.land(&[("some/path.rs", text("fn unreadable_thing() {}\n"))]);
    let mut source = project.source();
    source.bad.insert(*blake3::hash(b"fn unreadable_thing() {}\n").as_bytes());
    let engine = Engine::new(project.index(), source).unwrap();
    for q in [query("unreadable_thing"), Query { regex: true, ..query("unreadable_(") }] {
        let error = format!("{:?}", ask(&engine, &q, &Limits::default(), None).unwrap_err());
        assert!(!error.contains("path") && !error.contains("unreadable_"), "{error}");
    }
}
