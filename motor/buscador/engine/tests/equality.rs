//! The engine against reading every file of the tree, at the tip and at old changes.

mod common;

use std::collections::BTreeMap;

use common::{Project, ask};
use find_engine::{Engine, Limits, Query, Target};
use regex::RegexBuilder;

/// xorshift.
struct Rng(u64);

impl Rng {
    fn below(&mut self, n: usize) -> usize {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        (self.0 % n as u64) as usize
    }

    fn of<'a>(&mut self, all: &[&'a str]) -> &'a str {
        all[self.below(all.len())]
    }
}

const WORDS: &[&str] = &[
    "alpha", "Beta", "gamma_ray", "delta", "x", "(", ")", "{", "}", ".", "  ", "año", "ÑU", "_", "42", "fn ", "=",
    "ABC_123", "-7", "2026-12-26", "10.0.3.255",
];

/// Expressions the index only knows by the shape of what they match.
const SHAPES: &[&str] = &[
    r"\b[A-Z]{3}_[0-9]{3}\b",
    r"\b\d{4}-\d{2}-\d{2}\b",
    r"\b\d{1,3}(\.\d{1,3}){3}\b",
    r"[A-Z]{2,5}_\d{3,}",
    r"^\d{4}-",
    r"[a-z]+\d{2}[A-Z]",
    r"\d+-\d+$",
];

fn content(rng: &mut Rng) -> String {
    let mut out = String::new();
    for _ in 0..rng.below(30) {
        for _ in 0..rng.below(8) {
            out.push_str(rng.of(WORDS));
        }
        out.push('\n');
    }
    out
}

/// Path to content and the last change that touched it.
type Tree = BTreeMap<String, (String, u32)>;

#[test]
fn like_reading_everything() {
    let mut rng = Rng(0x9E37_79B9_7F4A_7C15);
    let mut project = Project::new();
    let mut trees: Vec<Tree> = Vec::new();
    let mut tree = Tree::new();
    let mut index = None;
    for tx in 1..=30u32 {
        let mut edits: BTreeMap<String, Option<String>> = BTreeMap::new();
        for _ in 0..1 + rng.below(4) {
            let path = format!("{}/f{}", rng.of(&["a", "a-b", "b", "b/c"]), rng.below(8));
            let new = (rng.below(5) > 0).then(|| content(&mut rng));
            edits.insert(path, new);
        }
        // Something always changes, so that no change is empty.
        edits.insert("zz".into(), Some(format!("change {tx}\n")));
        for (path, new) in &edits {
            match new {
                Some(c) if tree.get(path).is_some_and(|old| old.0 == *c) => {}
                Some(c) => drop(tree.insert(path.clone(), (c.clone(), tx))),
                None => drop(tree.remove(path)),
            }
        }
        let edits: Vec<(&str, Option<Vec<u8>>)> =
            edits.iter().map(|(p, c)| (p.as_str(), c.clone().map(String::into_bytes))).collect();
        project.land(&edits);
        trees.push(tree.clone());
        if tx == 20 {
            index = Some(project.index());
        }
    }
    let engine = Engine::new(index.unwrap(), project.source()).unwrap();

    let mut found = 0;
    for round in 0..600 {
        let at = if round % 2 == 0 { 30 } else { 1 + rng.below(30) as u32 };
        let tree = &trees[at as usize - 1];
        let lines: Vec<&str> = tree.values().flat_map(|f| f.0.lines()).filter(|l| !l.is_empty()).collect();
        let line: Vec<char> = rng.of(&lines).chars().collect();
        let from = rng.below(line.len());
        let mut piece: String = line[from..].iter().take(1 + rng.below(12)).collect();
        let regex = round % 3 == 0;
        if regex {
            piece = regex::escape(&piece);
            match rng.below(7) {
                5 | 6 => piece = rng.of(SHAPES).to_string(),
                0 => piece = format!("^{piece}"),
                1 => piece = format!("{piece}$"),
                2 => piece = format!(r"{piece}\w+"),
                3 => piece = format!("{piece}|{}", regex::escape(rng.of(WORDS))),
                _ => piece = format!("{piece}.{{0,3}}{}", regex::escape(rng.of(WORDS))),
            }
        }
        let query = Query {
            pattern: piece.clone(),
            regex,
            case: rng.below(2) == 0,
            word: rng.below(4) == 0,
            at: Some(at),
            ..Query::default()
        };
        let mut pattern = if regex { piece } else { regex::escape(&piece) };
        if query.word {
            pattern = format!(r"\b{{start-half}}(?:{pattern})\b{{end-half}}");
        }
        let check = RegexBuilder::new(&pattern).case_insensitive(!query.case).build().unwrap();

        let mut want = Vec::new();
        let mut paths: Vec<&String> = tree.keys().collect();
        paths.sort_by(|a, b| a.split('/').cmp(b.split('/')));
        for path in paths {
            let (content, tx) = &tree[path];
            for (i, line) in content.lines().enumerate() {
                if check.is_match(line) {
                    let spans: Vec<(u32, u32)> = check
                        .find_iter(line)
                        .filter(|m| !m.is_empty())
                        .map(|m| (m.start() as u32, m.end() as u32))
                        .collect();
                    want.push((path.clone(), *tx, i as u32 + 1, line.to_string(), spans));
                }
            }
        }

        let mut got = Vec::new();
        let mut query = query;
        // A reader of everything reads the index skipping what is not worth it, a restricted one
        // does not: neither that nor a read cap may change what all the pages hold.
        let never = |_: &str| false;
        let hides: Option<&dyn Fn(&str) -> bool> = if round % 4 < 2 { None } else { Some(&never) };
        let limits = Limits {
            max_read_bytes: if round % 5 == 0 { 2000 } else { 1 << 30 },
            max_files: 3 + rng.below(20),
            max_lines: 1000,
            per_file: 500,
            ..Limits::default()
        };
        loop {
            let answer = ask(&engine, &query, &limits, hides).unwrap();
            for f in answer.files {
                assert!(!f.more);
                got.extend(f.lines.into_iter().map(|l| (f.path.clone(), f.tx, l.n, l.text, l.spans)));
            }
            match answer.next {
                Some(next) => query.after = Some(next),
                None => break,
            }
        }
        assert_eq!(got, want, "{query:?}");
        found += usize::from(!want.is_empty());
    }
    assert!(found > 300, "only {found} queries had matches");
}

#[test]
fn stored_places_answer_like_parsing() {
    let rs = "// target: above\n#[inline]\nfn target() {\n    fn target_inner() {}\n}\nstruct Año;\nimpl Año {\n    /// 漢字\n    fn método_ñ(&self) {}\n}\n";
    let files = [
        ("a.rs", rs),
        ("b.py", "# above\r\n@wraps\r\ndef Target():\r\n    def target_in():\r\n        pass\r\n"),
        ("c.go", "package c\n\n// Target does.\nfunc target() {}\n\ntype T struct{}\n\nfunc (t T) Target() {}\n"),
        ("d.c", "#define TARGET 1\n\n/* above */\nint\ntarget(void)\n{\n    return 0;\n}\n"),
        ("e.ts", "/** \u{1f600} */\nexport class Target {\n    target(): void {}\n}\n"),
        // Mentions the name and defines another, or nothing.
        ("user.rs", "fn main() {\n    target();\n}\n"),
        ("note.txt", "call target() here\n"),
    ];
    let mut project = Project::new();
    project.land(&files.map(|(p, c)| (p, Some(c.as_bytes().to_vec()))));
    project.land(&[("a.rs", Some(format!("\n\n{rs}fn target_late() {{}}\n").into_bytes()))]);
    let index = project.index();
    for (path, content) in &files[1..] {
        let doc = index.find(blake3::hash(content.as_bytes()).as_bytes()).unwrap().unwrap();
        let places = index.places(doc).unwrap().unwrap();
        assert_eq!(places.is_empty(), *path == "note.txt", "{path}");
    }
    let stored = Engine::new(index, project.source()).unwrap();
    let parsed = Engine::new(project.bare_index(), project.source()).unwrap();
    let query = |pattern: &str, case, word, at| Query {
        pattern: pattern.into(),
        case,
        word,
        at: Some(at),
        kind: Target::Definitions,
        ..Query::default()
    };

    let mut found = 0;
    for pattern in ["target", "Target", "TARGET", "tar", "target_in", "año", "AÑO", "método_ñ", "mét", "main", "T"] {
        for (case, word, at) in (0..8).map(|i| (i & 1 == 1, i & 2 == 2, 1 + i / 4)) {
            let query = query(pattern, case, word, at);
            let want = ask(&parsed, &query, &Limits::default(), None).unwrap();
            assert_eq!(ask(&stored, &query, &Limits::default(), None).unwrap(), want, "{query:?}");
            found += want.files.iter().map(|f| f.defs.len()).sum::<usize>();
        }
    }
    assert!(found > 100, "only {found} definitions");

    // What the index says does not define the name is not even read.
    for (word, unreadable) in [(true, &["user.rs", "note.txt"][..]), (false, &["note.txt"])] {
        for case in [true, false] {
            let query = query("target", case, word, 2);
            let mut source = project.source();
            let contents = files.iter().filter(|f| unreadable.contains(&f.0));
            source.bad = contents.map(|f| *blake3::hash(f.1.as_bytes()).as_bytes()).collect();
            let blind = Engine::new(project.index(), source).unwrap();
            let want = ask(&parsed, &query, &Limits::default(), None).unwrap();
            assert_eq!(ask(&blind, &query, &Limits::default(), None).unwrap(), want, "{query:?}");
        }
    }
}

#[test]
fn a_shape_discards_without_reading() {
    // Long enough for the index to be worth asking.
    let files = [("hit", "ABC_123"), ("lower", "abc_123"), ("longer", "ABCD_1234")]
        .map(|(path, name)| (path, format!("x = {name};\n{}", "nothing here\n".repeat(2000))));
    let mut project = Project::new();
    project.land(&files.clone().map(|(p, c)| (p, Some(c.into_bytes()))));
    let mut source = project.source();
    source.bad = files[1..].iter().map(|f| *blake3::hash(f.1.as_bytes()).as_bytes()).collect();
    let engine = Engine::new(project.index(), source).unwrap();
    let query = Query {
        pattern: SHAPES[0].into(),
        regex: true,
        case: true,
        ..Query::default()
    };
    let never = |_: &str| false;
    for hides in [None, Some(&never as &dyn Fn(&str) -> bool)] {
        let answer = ask(&engine, &query, &Limits::default(), hides).unwrap();
        assert_eq!(answer.files.iter().map(|f| f.path.as_str()).collect::<Vec<_>>(), ["hit"]);
        assert_eq!(answer.cut, None);
    }
}

#[test]
fn stop_is_seen() {
    let mut project = Project::new();
    project.land(&[("a", Some(b"word\n".to_vec()))]);
    let engine = Engine::new(project.index(), project.source()).unwrap();
    let query = Query {
        pattern: "word".into(),
        ..Query::default()
    };
    let scope = find_engine::Scope { hides: None };
    let answer = engine.search(&query, &Limits::default(), &scope, &|| true).unwrap();
    assert_eq!((answer.cut, answer.files.len(), answer.next), (Some(find_engine::Cut::Time), 0, None));
}
