//! No false negatives: whatever a line matches, its grams satisfy the plan.

use find_grams::{Gram, Plan, Scratch, doc_grams, fold, plan, text_grams};

struct Rng(u64);

impl Rng {
    fn below(&mut self, n: usize) -> usize {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        (self.0 % n as u64) as usize
    }

    fn pick<T: Copy>(&mut self, items: &[T]) -> T {
        items[self.below(items.len())]
    }
}

const CHARS: &[char] = &[
    'a', 'b', 'c', 'f', 'o', 'r', 'k', 's', 'e', 'A', 'B', 'F', 'O', 'K', 'S', '0', '7', '_', ' ',
    '.', '(', '-', 'é', 'É', 'ß', 'ẞ', 'σ', 'Σ', 'ς', 'µ', 'μ', '中', '\u{212A}', '\u{017F}', '\r',
];

fn noise(rng: &mut Rng, out: &mut Vec<u8>, max: usize) {
    for _ in 0..rng.below(max + 1) {
        match rng.below(30) {
            0 => out.push(rng.pick(&[0xFF, 0xC3, 0xA9, 0xE2, 0x80])),
            1 => out.push(b'\n'),
            2 => out.extend_from_slice(b"\r\n"),
            _ => push_char(out, rng.pick(CHARS)),
        }
    }
}

fn push_char(out: &mut Vec<u8>, c: char) {
    out.extend_from_slice(c.encode_utf8(&mut [0; 4]).as_bytes());
}

/// Writes a random expression to `pattern` and a text it probably matches to `sample`.
fn expression(rng: &mut Rng, depth: usize, pattern: &mut String, sample: &mut Vec<u8>) {
    let choice = if depth >= 3 {
        rng.below(5)
    } else {
        rng.below(14)
    };
    match choice {
        11..=13 => classes(rng, pattern, sample),
        0..=2 => {
            for _ in 0..1 + rng.below(6) {
                let c = rng.pick(CHARS);
                pattern.push_str(&regex::escape(&c.to_string()));
                push_char(sample, c);
            }
        }
        3 => {
            let chars: Vec<char> = (0..1 + rng.below(4)).map(|_| rng.pick(CHARS)).collect();
            pattern.push('[');
            chars
                .iter()
                .for_each(|c| pattern.push_str(&regex::escape(&c.to_string())));
            pattern.push(']');
            push_char(sample, rng.pick(&chars));
        }
        4 => {
            let (p, s): (&str, &[u8]) = rng.pick(&[
                (".", b"q"),
                (r"\d", b"5"),
                (r"\w", "é".as_bytes()),
                (r"\s", b" "),
                (r"[^a]", b"z"),
                (r"[a-f]", b"d"),
                (r"\b", b""),
                (r"\B", b""),
                (r"^", b""),
                (r"$", b""),
                (r"(?-u:\xFF)", b"\xFF"),
                (r"(?-u:\xC3\xA9)", "é".as_bytes()),
                (r"(?-u:\xC3)(?-u:[\x80-\xBF])", "é".as_bytes()),
                (r"(?-u:[kK])", b"K"),
                (r"(?-u:\xC3)(?-u:[\xA8\xA9])", "é".as_bytes()),
                (r"(?i-u:fo)", b"FO"),
                (r"\r?", b"\r"),
                (r"\n?", b""),
                (r"(?:x\ny)?", b""),
                (r"[a&&b]?", b""),
            ]);
            pattern.push_str(p);
            sample.extend_from_slice(s);
        }
        5 | 6 => {
            for _ in 0..2 + rng.below(3) {
                expression(rng, depth + 1, pattern, sample);
            }
        }
        7 => {
            let branches = 2 + rng.below(3);
            let taken = rng.below(branches);
            pattern.push_str("(?:");
            for i in 0..branches {
                if i > 0 {
                    pattern.push('|');
                }
                let mut s = Vec::new();
                expression(rng, depth + 1, pattern, &mut s);
                if i == taken {
                    sample.extend(s);
                }
            }
            pattern.push(')');
        }
        8 => {
            pattern.push_str("(?i:");
            let mut s = Vec::new();
            expression(rng, depth + 1, pattern, &mut s);
            pattern.push(')');
            // Change the case of what the expression expects.
            for chunk in s.utf8_chunks() {
                for c in chunk.valid().chars() {
                    let other = match c {
                        'k' if rng.below(2) == 0 => '\u{212A}',
                        's' if rng.below(2) == 0 => '\u{017F}',
                        'σ' => rng.pick(&['Σ', 'ς']),
                        'µ' => 'μ',
                        'ß' => 'ẞ',
                        c if c.is_lowercase() => c.to_uppercase().next().unwrap(),
                        c => c.to_lowercase().next().unwrap(),
                    };
                    push_char(sample, if rng.below(2) == 0 { other } else { c });
                }
                sample.extend_from_slice(chunk.invalid());
            }
        }
        _ => {
            let (op, min, max) = rng.pick(&[
                ("?", 0, 1),
                ("*", 0, 3),
                ("+", 1, 3),
                ("{2}", 2, 2),
                ("{3}", 3, 3),
                ("{1,3}", 1, 3),
                ("{2,}", 2, 4),
                ("{9,11}", 9, 11),
                ("{0}", 0, 0),
                ("+?", 1, 3),
            ]);
            let mut inner = String::new();
            let mut s = Vec::new();
            expression(rng, depth + 1, &mut inner, &mut s);
            pattern.push_str(&format!("(?:{inner}){op}"));
            for _ in 0..min + rng.below(max - min + 1) {
                sample.extend_from_slice(&s);
            }
        }
    }
}

/// Adjacent classes, the shape that is spelled out into trigrams.
fn classes(rng: &mut Rng, pattern: &mut String, sample: &mut Vec<u8>) {
    let atoms: &[(&str, &[char])] = &[
        ("[A-Z]", &['A', 'K', 'S', 'Z']),
        ("[a-z]", &['a', 'k', 's', 'z']),
        ("(?i:[a-z])", &['a', 'B', '\u{212A}', '\u{017F}']),
        ("[0-9]", &['0', '7']),
        ("[0-9a-f]", &['0', '9', 'a', 'f']),
        (r"\d", &['1', '\u{663}', '\u{FF13}', '\u{1D7D9}']),
        (r"(?-u:\d)", &['1', '8']),
        (r"(?-u:\w)", &['_', 'x', 'Q', '4']),
        (r"\w", &['_', 'é', '中', 'w']),
        (r#"[^"]"#, &['x', ' ', 'é']),
        (r"[^x]", &['y', '中']),
        ("[é-ü]", &['é', 'ñ', 'ü']),
        ("[σß_]", &['Σ', 'ς', 'ß', 'ẞ', '_']),
        (r"\s", &[' ', '\t', '\u{2003}']),
        ("[sd]", &['s', 'd']),
        ("_", &['_']),
        (r"\.", &['.']),
        ("%", &['%']),
        ("0x", &['0']),
        ("Error", &['E']),
    ];
    for _ in 0..2 + rng.below(5) {
        let (atom, chars) = rng.pick(atoms);
        let (op, min, max) = rng.pick(&[
            ("", 1, 1),
            ("", 1, 1),
            ("{2}", 2, 2),
            ("{3}", 3, 3),
            ("{4,}", 4, 6),
            ("{32}", 32, 32),
            ("+", 1, 4),
            ("*", 0, 2),
            ("{2,3}", 2, 3),
        ]);
        // A repetition of a literal of several letters applies to the last one only.
        let whole = atom == "0x" || atom == "Error";
        pattern.push_str(atom);
        if !whole {
            pattern.push_str(op);
        }
        let times = if whole {
            1
        } else {
            min + rng.below(max - min + 1)
        };
        for _ in 0..times {
            match atom {
                "0x" | "Error" => sample.extend_from_slice(atom.as_bytes()),
                _ => push_char(sample, rng.pick(chars)),
            }
        }
    }
}

fn holds(plan: &Plan, grams: &[Gram]) -> bool {
    match plan {
        Plan::All => true,
        Plan::Nothing => false,
        Plan::Gram(g) => grams.binary_search(g).is_ok(),
        Plan::And(all) => all.iter().all(|p| holds(p, grams)),
        Plan::Or(any) => any.iter().any(|p| holds(p, grams)),
    }
}

fn parse(pattern: &str) -> regex_syntax::hir::Hir {
    regex_syntax::ParserBuilder::new()
        .utf8(false)
        .build()
        .parse(pattern)
        .unwrap()
}

#[test]
fn every_matching_line_satisfies_the_plan() {
    let mut rng = Rng(0x5EED_1234_ABCD_9876);
    let mut scratch = Scratch::default();
    let mut grams = Vec::new();
    let mut checked = 0;
    for _ in 0..20_000 {
        let mut pattern = String::new();
        let mut sample = Vec::new();
        expression(&mut rng, 0, &mut pattern, &mut sample);
        let Ok(re) = regex::bytes::Regex::new(&pattern) else {
            continue;
        };
        let hir = parse(&pattern);
        let wanted = plan(&hir);
        for _ in 0..4 {
            let mut text = Vec::new();
            noise(&mut rng, &mut text, 6);
            text.extend_from_slice(&sample);
            noise(&mut rng, &mut text, 6);
            // A `\r` ends a line too: the engine checks the lines this way.
            for line in text.split(|&b| b == b'\n' || b == b'\r') {
                if !re.is_match(line) {
                    continue;
                }
                // The grams of the line alone: a subset of those of its document.
                doc_grams(line, &mut scratch, &mut grams);
                assert!(
                    holds(&wanted, &grams),
                    "pattern {pattern:?} line {:?} {line:?}\nplan {wanted:?}",
                    String::from_utf8_lossy(line)
                );
                checked += usize::from(wanted != Plan::All);
            }
        }
    }
    // The check means something only if many matches had something required of them.
    assert!(checked > 5_000, "{checked}");
}

#[test]
fn grams_of_any_part_of_a_line_are_in_the_document() {
    let mut rng = Rng(0xC0FF_EE00_1234_5678);
    let mut scratch = Scratch::default();
    let (mut grams, mut folded) = (Vec::new(), Vec::new());
    for _ in 0..300 {
        let mut text = Vec::new();
        noise(&mut rng, &mut text, 120);
        doc_grams(&text, &mut scratch, &mut grams);
        assert!(grams.windows(2).all(|w| w[0] < w[1]));
        for line in text.split(|&b| b == b'\n') {
            fold(line, &mut folded);
            for start in 0..folded.len() {
                for end in start + 1..=folded.len() {
                    for gram in text_grams(&folded[start..end]) {
                        assert!(grams.binary_search(&gram).is_ok(), "{line:?}");
                    }
                }
            }
        }
    }
}

/// A plan of `All` would pass the tests above: these say how much is asked for.
#[test]
fn plans_ask_for_what_they_can() {
    let grams = |text: &str| {
        let mut scratch = Scratch::default();
        let mut out = Vec::new();
        doc_grams(text.as_bytes(), &mut scratch, &mut out);
        out
    };
    for (pattern, matching, other) in [
        ("foo[ab]bar", "foobbar", "foo bar"),
        ("(?i)kernels", "\u{212A}ERNEL\u{017F}", "kern els"),
        ("colou?r_name", "color_name", "colr name"),
        ("(hello|world)+!!", "worldhello!!", "hell, word!!"),
        (r"fn\s+parse_line\(", "fn  parse_line(", "fn parse(line"),
        ("ab{3}c", "abbbc", "abc"),
        (r"\b[A-Z]{3}_[0-9]{3}\b", "ABC_123", "abc 123 a_1 ab-12"),
        ("0x[0-9a-f]{8}", "0xdeadbeef", "0 x deadbeef"),
        (r"(?-u:\d+\.\d+\.\d+)", "10.2.33", "1 . 2 3.x"),
        (r"(?-u:\w+_\w+\()", "a_b(", "a _ b ("),
        (r"q[0-9]x|zz[ab]", "q7x", "q7 x zz"),
        // By their shape: the trigrams of the other text would do.
        (r"\b[A-Z]{3}_[0-9]{3}\b", "x=ABC_123", "abc_123 ABC_DEF_1234"),
        (r"\b\d{4}-\d{2}-\d{2}\b", "2026-12-26", "2026-1-2 12-26-2026"),
        (r"\b\d{1,3}(\.\d{1,3}){3}\b", "at 10.0.255.1:", "1.2 10.255 3.14"),
        ("[aeiou]{6}", "an EUOUAE.", "aeiou eau, queue"),
        (r"^\d{5}$", "x\r12345\r\ny", "x12345\r1234"),
        (r"\bv\d+\.\d+\.\d+\b", "v1.20.3", "v1.20 1.20.3"),
        (r"[A-Z][a-z]+[0-9]{3}[A-Z]", "xPort123A", "Port12A 123 A"),
        ("[0-9a-f]{40}", "da39a3ee5e6b4b0d3255bfef95601890afd80709", "da39a3ee5e6b4b0d3255bfef95601890afd8070"),
        (r"^\d{5}$", "12345", "123456 x12345"),
        ("[A-Z]{8}", "a b cd ABCDEFGH", "ABCDEFG HIJKLMN"),
        ("[a-z]{20}", "x = abcdefghijklmnopqrst;", "abcdefghijklmnopqrs tuvwxyz"),
        (r"\b[A-Z]{12}\b", "=ABCDEFGHIJKL", "ABCDEFGHIJ_KLMNOP abcdefghijkl"),
    ] {
        let wanted = plan(&parse(pattern));
        assert!(holds(&wanted, &grams(matching)), "{pattern}");
        assert!(!holds(&wanted, &grams(other)), "{pattern}: {wanted:?}");
    }
    for pattern in ["a*", r"\w+", "foo|.", "x?", r"(?-u:\xff\xfe\xfd)"] {
        assert_eq!(plan(&parse(pattern)), Plan::All, "{pattern}");
    }
}
