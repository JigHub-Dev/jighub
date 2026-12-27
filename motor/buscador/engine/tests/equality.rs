//! The engine against reading every file of the tree, at the tip and at old changes.

mod common;

use std::collections::BTreeMap;

use common::{Project, ask};
use find_engine::{Engine, Limits, Query, Target};
use find_source::is_text;
use regex::bytes::RegexBuilder;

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
    // Letters and digits beyond ASCII against the boundaries: they decide where a match may be.
    "é", "٢٠٢٦-١٢-٢٦",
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

/// As jighub writes them.
const TRANSLATED: &[&str] = &[
    r"(?-u:\b)(?i:año)(?-u:\b)",
    r"(?-u:\b)(?i:alpha|beta)",
    r"(?m:^)[0-9]+(?m:$)",
    r"(?i:ABC)_123(?m:$)",
    r"a*",
    r"x*(?m:$)",
];

/// Mostly text with any line ending; now and then what is never searched.
fn content(rng: &mut Rng) -> Vec<u8> {
    let mut out = Vec::new();
    for _ in 0..rng.below(30) {
        for _ in 0..rng.below(8) {
            out.extend_from_slice(rng.of(WORDS).as_bytes());
        }
        out.extend_from_slice(rng.of(&["\n", "\n", "\n", "\r\n", "\r"]).as_bytes());
    }
    let word = b"alpha Beta 42\n";
    match rng.below(30) {
        0 => out.extend_from_slice(b"alpha a\xf1o\n"),
        1 => out.extend_from_slice(b"alpha \0\n"),
        2 => out.extend_from_slice("alpha ".repeat(4000).as_bytes()),
        3 => out.extend_from_slice(&word.repeat((1 << 20) / word.len() + 1)),
        _ => {}
    }
    out
}

/// The lines of a text as they are shown.
fn lines(content: &[u8]) -> Vec<String> {
    let text = std::str::from_utf8(content).unwrap().replace("\r\n", "\n").replace('\r', "\n");
    text.lines().map(String::from).collect()
}

/// Path to content and the last change that touched it.
type Tree = BTreeMap<String, (Vec<u8>, u32)>;

#[test]
fn like_reading_everything() {
    let mut rng = Rng(0x9E37_79B9_7F4A_7C15);
    let mut project = Project::new();
    let mut trees: Vec<Tree> = Vec::new();
    let mut tree = Tree::new();
    let mut index = None;
    for tx in 1..=30u32 {
        let mut edits: BTreeMap<String, Option<Vec<u8>>> = BTreeMap::new();
        for _ in 0..1 + rng.below(4) {
            let path = format!("{}/f{}", rng.of(&["a", "a-b", "b", "b/c"]), rng.below(8));
            let new = (rng.below(5) > 0).then(|| content(&mut rng));
            edits.insert(path, new);
        }
        // Something always changes, so that no change is empty.
        edits.insert("zz".into(), Some(format!("change {tx}\n").into_bytes()));
        for (path, new) in &edits {
            match new {
                Some(c) if tree.get(path).is_some_and(|old| old.0 == *c) => {}
                Some(c) => drop(tree.insert(path.clone(), (c.clone(), tx))),
                None => drop(tree.remove(path)),
            }
        }
        let edits: Vec<(&str, Option<Vec<u8>>)> =
            edits.iter().map(|(p, c)| (p.as_str(), c.clone())).collect();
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
        let all: Vec<String> = tree.values().filter(|f| is_text(&f.0)).flat_map(|f| lines(&f.0)).collect();
        let all: Vec<&str> = all.iter().map(String::as_str).filter(|l| !l.is_empty()).collect();
        let line: Vec<char> = rng.of(&all).chars().collect();
        let from = rng.below(line.len());
        let mut piece: String = line[from..].iter().take(1 + rng.below(12)).collect();
        let regex = round % 3 == 0;
        if round % 15 == 0 {
            piece = rng.of(TRANSLATED).to_string();
        } else if regex {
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
        let some = |rng: &mut Rng| if rng.below(8) == 0 { vec![rng.of(WORDS).to_uppercase()] } else { Vec::new() };
        let all_of = some(&mut rng);
        let none_of = some(&mut rng);
        let paths: Vec<String> = match rng.below(8) {
            0 => tree.keys().filter(|_| rng.below(2) == 0).cloned().chain(["no/such".into()]).collect(),
            _ => Vec::new(),
        };
        let query = Query {
            all: all_of.clone(),
            none: none_of.clone(),
            paths: paths.clone(),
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
        // The map is already in the order of the bytes of the paths.
        for (path, (content, tx)) in tree {
            if !is_text(content) || (!paths.is_empty() && !paths.contains(path)) {
                continue;
            }
            let lines = lines(content);
            let folded = lines.join("\n").to_lowercase();
            let has = |t: &String| folded.contains(&t.to_lowercase());
            if !all_of.iter().all(has) || none_of.iter().any(has) {
                continue;
            }
            for (i, line) in lines.iter().enumerate() {
                let spans: Vec<(u32, u32)> = check
                    .find_iter(line.as_bytes())
                    .filter(|m| !m.is_empty())
                    .map(|m| (m.start() as u32, m.end() as u32))
                    .collect();
                if !spans.is_empty() {
                    let count = spans.len() as u32;
                    want.push((path.clone(), Some(*tx), i as u32 + 1, line.to_string(), spans, count));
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
                got.extend(f.lines.into_iter().map(|l| (f.path.clone(), f.tx, l.n, l.text, l.spans, l.matches)));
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
    assert_eq!((answer.cut, answer.files.len(), answer.next), (Some(find_engine::Cut::Time), 0, Some(String::new())));
}
