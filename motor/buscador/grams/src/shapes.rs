//! The shape of a text: which kind of character is where, for expressions that name no letters.
//!
//! `\b[A-Z]{3}_[0-9]{3}\b` asks for trigrams that nearly every file of code has. Its shape, three
//! capitals, an underscore and three digits between two edges, is in very few. Every character is one
//! of eight symbols, and a document has as grams the windows of `WIDTH` symbols that include a digit:
//! without one they would be as many as the words, and say as little. Lines are padded, so that what
//! is at an end of one has windows too. Long runs of digits, of hexadecimal digits, of letters and
//! digits and of capitals are grams of their own: hashes, keys, identifiers and names of constants. So
//! are runs of vowels, the one class of letters small enough to be asked for on its own.

use std::sync::LazyLock;

use regex_syntax::hir::{Class, ClassBytes, ClassUnicode, ClassUnicodeRange, Hir, HirKind, Look};

use crate::{Gram, Plan, and, or};

/// Grams of windows are from here on, above every trigram.
pub(crate) const WINDOW: Gram = 1 << 29;
/// And those of runs from here: the kind, then the length.
const RUN: Gram = 1 << 30;
/// Symbols of a window.
pub(crate) const WIDTH: usize = 8;
const MASK: Gram = (1 << (3 * WIDTH)) - 1;
/// Symbols written before and after each line.
const PAD: usize = 3;

const DIGIT: u8 = 0;
const LOWER: u8 = 1;
const UPPER: u8 = 2;
const UNDER: u8 = 3;
const DASH: u8 = 4;
const DOT: u8 = 5;
/// Any other ASCII, and what is beyond the ends of a line.
const OTHER: u8 = 6;
/// Beyond ASCII and not a digit, or not UTF-8.
const FOREIGN: u8 = 7;
/// What an edge of a word may have on its other side.
const NOT_WORD: u8 = 1 << DASH | 1 << DOT | 1 << OTHER | 1 << FOREIGN;

/// The kinds of runs, and the lengths each is known by.
const DIGITS: u8 = 1;
const HEX: u8 = 2;
const ALNUM: u8 = 4;
const CAPITALS: u8 = 8;
/// Of the folded text, unlike the others: see `vowel_runs`.
const VOWELS: u8 = 16;
const RUNS: [(u8, &[u32]); 5] = [
    (DIGITS, &[10, 12, 16]),
    (HEX, &[12, 16, 24, 32, 40, 64]),
    (ALNUM, &[20, 24, 32, 40, 64]),
    (CAPITALS, &[8, 10, 12, 16]),
    (VOWELS, &[4, 5, 6]),
];

fn run_gram(kind: u8, length: u32) -> Gram {
    RUN | Gram::from(kind) << 8 | length
}

/// Symbol and kinds of run of each ASCII character.
const ASCII: [(u8, u8); 128] = {
    let mut table = [(OTHER, 0); 128];
    let mut b = 0;
    while b < 128 {
        let c = b as u8;
        table[b] = match c {
            b'0'..=b'9' => (DIGIT, DIGITS | HEX | ALNUM),
            b'a' | b'e' => (LOWER, HEX | ALNUM | VOWELS),
            b'i' | b'o' | b'u' => (LOWER, ALNUM | VOWELS),
            b'A' | b'E' => (UPPER, HEX | ALNUM | CAPITALS | VOWELS),
            b'I' | b'O' | b'U' => (UPPER, ALNUM | CAPITALS | VOWELS),
            b'a'..=b'f' => (LOWER, HEX | ALNUM),
            b'g'..=b'z' => (LOWER, ALNUM),
            b'A'..=b'F' => (UPPER, HEX | ALNUM | CAPITALS),
            b'G'..=b'Z' => (UPPER, ALNUM | CAPITALS),
            b'_' => (UNDER, 0),
            b'-' => (DASH, 0),
            b'.' => (DOT, 0),
            _ => (OTHER, 0),
        };
        b += 1;
    }
    table
};

fn perl(class: &str) -> ClassUnicode {
    match regex_syntax::parse(class).map(Hir::into_kind) {
        Ok(HirKind::Class(Class::Unicode(class))) => class,
        _ => unreachable!("{class} is a class"),
    }
}

/// The digits of every script: `\d`.
static DECIMAL: LazyLock<ClassUnicode> = LazyLock::new(|| perl(r"\d"));
static WORD: LazyLock<ClassUnicode> = LazyLock::new(|| perl(r"\w"));

fn is_decimal(c: char) -> bool {
    let ranges = DECIMAL.ranges();
    let after = ranges.partition_point(|r| r.start() <= c);
    after > 0 && c <= ranges[after - 1].end()
}

fn char_symbol(c: char) -> (u8, u8) {
    match c {
        c if c.is_ascii() => ASCII[c as usize],
        // They match ASCII letters when case is ignored.
        '\u{212A}' | '\u{017F}' => (FOREIGN, ALNUM),
        c if is_decimal(c) => (DIGIT, DIGITS),
        _ => (FOREIGN, 0),
    }
}

/// Symbol, kinds of run and length of the first character of `rest`.
#[inline]
fn first(rest: &[u8]) -> (u8, u8, usize) {
    let lead = rest[0];
    if lead < 0x80 {
        let (symbol, kinds) = ASCII[usize::from(lead)];
        return (symbol, kinds, 1);
    }
    let len = match lead {
        0xC2..=0xDF => 2,
        0xE0..=0xEF => 3,
        0xF0..=0xF4 => 4,
        _ => 1,
    };
    let decoded = rest.get(..len).and_then(|s| std::str::from_utf8(s).ok()).and_then(|s| s.chars().next());
    match decoded {
        Some(c) => {
            let (symbol, kinds) = char_symbol(c);
            (symbol, kinds, len)
        }
        None => (FOREIGN, 0, 1),
    }
}

/// The shortest run that is indexed, in bytes: no character has fewer than one.
const SHORTEST: usize = 8;

/// Whether a part this short may have a run at all, by the characters that any would cover: most
/// parts are words, and end here.
fn may_have_run(part: &[u8]) -> bool {
    let kinds = |i: usize| match part.get(i) {
        Some(&b) if b < 0x80 => ASCII[usize::from(b)].1,
        Some(_) => 0xFF,
        None => 0,
    };
    // One of 8 covers the 8th or the 16th, and one of 12, the 12th. Those of ALNUM do not fit.
    part.len() >= 20 || (kinds(7) | kinds(15)) & (CAPITALS | DIGITS) != 0 || kinds(11) & HEX != 0
}

/// Calls `emit` for the runs within `part`.
fn part_runs(mut part: &[u8], emit: &mut impl FnMut(Gram)) {
    if part.len() < SHORTEST || !may_have_run(part) {
        return;
    }
    const KINDS: usize = RUNS.len() - 1;
    let (mut lengths, mut longest) = ([0u32; KINDS], [0u32; KINDS]);
    while !part.is_empty() {
        let (_, kinds, len) = first(part);
        part = &part[len..];
        for i in 0..KINDS {
            lengths[i] = (lengths[i] + 1) * u32::from(kinds & RUNS[i].0 != 0);
            longest[i] = longest[i].max(lengths[i]);
        }
    }
    for ((kind, levels), longest) in RUNS.into_iter().zip(longest) {
        levels.iter().filter(|&&l| l <= longest).for_each(|&l| emit(run_gram(kind, l)));
    }
}

fn is_vowel(b: u8) -> bool {
    b < 0x80 && ASCII[usize::from(b)].1 & VOWELS != 0
}

/// Adds the runs of vowels of a folded text to `out`. Most texts have not even three in a row, and
/// their trigrams tell.
pub(crate) fn vowel_runs(folded: &[u8], trigrams: &[Gram], out: &mut Vec<Gram>) {
    if !trigrams.iter().any(|gram| gram.to_be_bytes()[1..].iter().all(|&b| is_vowel(b))) {
        return;
    }
    let longest = folded.split(|&b| !is_vowel(b)).map(<[u8]>::len).max().unwrap_or(0);
    let (kind, levels) = RUNS[RUNS.len() - 1];
    out.extend(levels.iter().filter(|&&l| l as usize <= longest).map(|&l| run_gram(kind, l)));
}

/// Whether a digit of any script may start with this byte. Accented letters, most punctuation and
/// Chinese do not.
#[inline]
fn may_be_digit(b: u8) -> bool {
    (b.wrapping_sub(b'0') < 10) | (b.wrapping_sub(0xD9) < 9) | (b >= 0xEA)
}

/// Calls `emit` for every gram of the shape of one line, repeats included.
pub(crate) fn line_shapes(line: &[u8], mut emit: impl FnMut(Gram)) {
    // Most lines have no digit, so no window either. Without a branch it is done many bytes at a time.
    let windows = line.iter().fold(false, |any, &b| any | may_be_digit(b));
    if !windows {
        // Any run long enough covers one of these places.
        let in_run = |b: &u8| *b >= 0x80 || ASCII[usize::from(*b)].1 != 0;
        let (mut from, mut at) = (0, SHORTEST - 1);
        while at < line.len() {
            if in_run(&line[at]) {
                let start = at - line[from..at].iter().rev().take_while(|b| in_run(b)).count();
                from = at + line[at..].iter().take_while(|b| in_run(b)).count();
                part_runs(&line[start..from], &mut emit);
                at = from;
            }
            at += SHORTEST;
        }
        return;
    }
    let mut state = State {
        code: 0,
        since: WIDTH,
        filled: 0,
    };
    for _ in 0..PAD {
        state.push(OTHER, &mut emit);
    }
    let (mut at, mut start) = (0, 0);
    while at < line.len() {
        let (symbol, kinds, len) = first(&line[at..]);
        state.push(symbol, &mut emit);
        if kinds == 0 {
            part_runs(&line[start..at], &mut emit);
            start = at + len;
        }
        at += len;
    }
    part_runs(&line[start..], &mut emit);
    for _ in 0..PAD {
        state.push(OTHER, &mut emit);
    }
}

struct State {
    code: Gram,
    /// Symbols since the last digit.
    since: usize,
    filled: usize,
}

impl State {
    #[inline]
    fn push(&mut self, symbol: u8, emit: &mut impl FnMut(Gram)) {
        self.code = (self.code << 3 | Gram::from(symbol)) & MASK;
        self.since = if symbol == DIGIT { 0 } else { self.since + 1 };
        self.filled += 1;
        if self.since < WIDTH && self.filled >= WIDTH {
            emit(WINDOW | self.code);
        }
    }
}

/// Most grams one window may spell out, and all of a plan together.
const MAX_GROUP: usize = 1100;
const MAX_TOTAL: usize = 6000;
/// Most copies of a repeated expression that are spelled out: the longest run that is indexed.
const MAX_COPIES: u32 = 64;
const MAX_ITEMS: usize = 1024;

#[derive(Clone, Copy, PartialEq, Eq)]
struct Position {
    /// The symbols it may be, one bit each.
    symbols: u8,
    /// The kinds of run all its characters belong to.
    kinds: u8,
    /// All its characters are part of words.
    word: bool,
}

const ANY: Position = Position { symbols: 0xFF, kinds: 0, word: false };

#[derive(Clone)]
enum Item {
    Position(Position),
    /// What comes before and after is not adjacent.
    Break,
    /// The edge of a word, or of a line.
    Word,
    Line,
    Either(Vec<Vec<Item>>),
}

/// What the shape of the matches of `hir` requires.
pub(crate) fn shapes(hir: &Hir) -> Plan {
    let mut items = Vec::new();
    read(hir, &mut items);
    let mut budget = MAX_TOTAL;
    let inner = require(&items, &mut budget);
    and([inner, end_windows(hir, false, &mut budget), end_windows(hir, true, &mut budget)])
}

fn read(hir: &Hir, out: &mut Vec<Item>) {
    if out.len() > MAX_ITEMS {
        out.push(Item::Break);
        return;
    }
    match hir.kind() {
        HirKind::Empty => {}
        HirKind::Look(look) => out.extend(match look {
            Look::WordUnicode | Look::WordStartUnicode | Look::WordEndUnicode => Some(Item::Word),
            Look::Start | Look::End | Look::StartLF | Look::EndLF | Look::StartCRLF | Look::EndCRLF => Some(Item::Line),
            _ => None,
        }),
        HirKind::Literal(literal) => match std::str::from_utf8(&literal.0) {
            Ok(text) => out.extend(text.chars().map(|c| {
                if c == '\n' {
                    return Item::Break;
                }
                let (symbol, kinds) = char_symbol(c);
                Item::Position(Position { symbols: 1 << symbol, kinds, word: regex_syntax::is_word_character(c) })
            })),
            Err(_) => out.push(Item::Break),
        },
        HirKind::Class(class) => out.push(position(class).map_or(Item::Break, Item::Position)),
        HirKind::Capture(capture) => read(&capture.sub, out),
        HirKind::Concat(parts) => parts.iter().for_each(|p| read(p, out)),
        HirKind::Alternation(branches) => {
            let branches = branches.iter().map(|b| {
                let mut items = Vec::new();
                read(b, &mut items);
                items
            });
            let either = Item::Either(branches.collect());
            out.push(either);
        }
        HirKind::Repetition(rep) => {
            if rep.max == Some(0) {
                return;
            }
            if rep.min == 0 {
                out.push(Item::Break);
                return;
            }
            let mut once = Vec::new();
            read(&rep.sub, &mut once);
            // As many copies as a run may need. When there may be more, the first ones follow what
            // precedes and the last ones precede what follows.
            let copies = rep.min.min(MAX_COPIES);
            let open = rep.max != Some(copies);
            for side in 0..1 + usize::from(open) {
                if side == 1 {
                    out.push(Item::Break);
                }
                for _ in 0..copies {
                    if out.len() + once.len() > MAX_ITEMS {
                        out.push(Item::Break);
                        return;
                    }
                    out.extend_from_slice(&once);
                }
            }
        }
    }
}

fn position(class: &Class) -> Option<Position> {
    let unicode = match class {
        Class::Unicode(class) => class.clone(),
        // A byte above ASCII is part of a character.
        Class::Bytes(class) => ascii_class(class)?,
    };
    let mut out = Position { symbols: 0, kinds: DIGITS | HEX | ALNUM | CAPITALS | VOWELS, word: true };
    let mut foreign = Vec::new();
    for range in unicode.ranges() {
        // A match stays within a line, but nothing is required across a `\n`.
        if range.start() <= '\n' && '\n' <= range.end() {
            return None;
        }
        for c in range.start()..=range.end().min('\x7F') {
            let (symbol, kinds) = ASCII[c as usize];
            out.symbols |= 1 << symbol;
            out.kinds &= kinds;
        }
        if !range.end().is_ascii() {
            foreign.push(ClassUnicodeRange::new(range.start().max('\u{80}'), range.end()));
        }
    }
    if !foreign.is_empty() {
        let foreign = ClassUnicode::new(foreign);
        let mut decimal = foreign.clone();
        decimal.intersect(&DECIMAL);
        if !decimal.ranges().is_empty() {
            out.symbols |= 1 << DIGIT;
            out.kinds &= DIGITS;
        }
        let mut other = foreign;
        other.difference(&DECIMAL);
        if !other.ranges().is_empty() {
            out.symbols |= 1 << FOREIGN;
            let letters = |r: &ClassUnicodeRange| r.start() == r.end() && matches!(r.start(), '\u{212A}' | '\u{017F}');
            out.kinds &= if other.ranges().iter().all(letters) { ALNUM } else { 0 };
        }
    }
    let mut rest = unicode;
    rest.difference(&WORD);
    out.word = rest.ranges().is_empty();
    // An empty class matches nothing: whoever reads the plan of the trigrams knows.
    (out.symbols != 0).then_some(out)
}

fn ascii_class(class: &ClassBytes) -> Option<ClassUnicode> {
    class.is_ascii().then(|| {
        let ranges = class.ranges().iter().map(|r| ClassUnicodeRange::new(r.start().into(), r.end().into()));
        ClassUnicode::new(ranges)
    })
}

/// Adjacent positions, and how many of the first and of the last may be beyond the line.
#[derive(Default)]
struct Stretch {
    positions: Vec<Position>,
    edges: [usize; 2],
}

fn stretches(items: &[Item]) -> Vec<Stretch> {
    let edge = |symbols: u8| Position { symbols, kinds: 0, word: false };
    let mut out = Vec::new();
    let mut now = Stretch::default();
    for (i, item) in items.iter().enumerate() {
        let looks = |item: &&Item| matches!(item, Item::Word | Item::Line);
        let next = items[i + 1..].iter().find(|item| !looks(item));
        match item {
            Item::Position(p) => now.positions.push(*p),
            Item::Break | Item::Either(_) => out.push(std::mem::take(&mut now)),
            Item::Word | Item::Line => {
                let beyond = match item {
                    Item::Line => 1 << OTHER,
                    _ => NOT_WORD,
                };
                let holds = |p: &Position| matches!(item, Item::Line) || p.word;
                match (now.positions.last(), next) {
                    // Between two known positions it adds nothing.
                    (Some(_), Some(Item::Position(_))) => {}
                    (None, Some(Item::Position(p))) if holds(p) => {
                        now.positions.push(edge(beyond));
                        now.edges[0] = 1;
                    }
                    (Some(p), _) if now.edges[1] == 0 && holds(p) => {
                        now.positions.push(edge(beyond));
                        now.edges[1] = 1;
                    }
                    _ => {}
                }
            }
        }
    }
    out.push(now);
    out
}

fn require(items: &[Item], budget: &mut usize) -> Plan {
    let mut needs = Vec::new();
    for stretch in stretches(items) {
        for (kind, levels) in RUNS {
            let longest = stretch.positions.chunk_by(|a, b| (a.kinds & kind != 0) == (b.kinds & kind != 0));
            let longest = longest.filter(|run| run[0].kinds & kind != 0).map(<[Position]>::len).max().unwrap_or(0);
            if let Some(&level) = levels.iter().rev().find(|&&l| l as usize <= longest) {
                needs.push(Plan::Gram(run_gram(kind, level)));
            }
        }
        needs.push(windows(&stretch, budget));
    }
    for item in items {
        if let Item::Either(branches) = item {
            let branches: Vec<Plan> = branches.iter().map(|b| require(b, budget)).collect();
            needs.push(or(branches));
        }
    }
    and(needs)
}

/// The windows of a stretch, the cheapest first. A short one borrows positions around it, of which
/// nothing is known.
fn windows(stretch: &Stretch, budget: &mut usize) -> Plan {
    let known = stretch.positions.len();
    let mut positions = Vec::new();
    if known < WIDTH {
        positions.extend(std::iter::repeat_n(ANY, PAD - stretch.edges[0]));
    }
    positions.extend_from_slice(&stretch.positions);
    if known < WIDTH {
        positions.extend(std::iter::repeat_n(ANY, PAD - stretch.edges[1]));
    }
    let mut found: Vec<(usize, Vec<u8>)> = positions
        .windows(WIDTH)
        .map(|w| w.iter().map(|p| p.symbols).collect::<Vec<u8>>())
        .filter(|w| has_digit(w))
        .map(|w| (cost(&w), w))
        .filter(|(cost, _)| *cost <= MAX_GROUP)
        .collect();
    found.sort_unstable();
    found.dedup();
    let mut needs = Vec::new();
    for (cost, window) in found {
        if cost > *budget {
            break;
        }
        *budget -= cost;
        needs.push(or(spell(&window)));
    }
    and(needs)
}

fn cost(window: &[u8]) -> usize {
    window.iter().map(|s| s.count_ones() as usize).product()
}

fn has_digit(window: &[u8]) -> bool {
    window.contains(&(1 << DIGIT))
}

/// The grams of a window whose positions may be several symbols.
fn spell(window: &[u8]) -> impl Iterator<Item = Plan> + use<> {
    let mut codes: Vec<Gram> = vec![0];
    for symbols in window {
        let each = (0..8).filter(|s| symbols >> s & 1 == 1);
        codes = codes.iter().flat_map(|code| each.clone().map(move |s| code << 3 | s)).collect();
    }
    codes.into_iter().map(|code| Plan::Gram(WINDOW | code))
}

/// Most ways an expression may start, or end, that are spelled out.
const MAX_PATHS: usize = 256;

/// One way to start: positions and edges, up to `WIDTH` positions.
#[derive(Clone, Default)]
struct Path {
    items: Vec<Item>,
    positions: usize,
    /// Nothing can be added: it is long enough, or what follows is not known.
    closed: bool,
}

/// The windows at the start of a match, or at its end. In `\d+\.\d+\.\d+` no two dots are at a known
/// distance, but there are few ways to fill a window from an end.
fn end_windows(hir: &Hir, back: bool, budget: &mut usize) -> Plan {
    let Some(paths) = paths(hir, back, vec![Path::default()]) else { return Plan::All };
    let mut found = Vec::new();
    for mut path in paths {
        if back {
            path.items.reverse();
        }
        let Some(stretch) = stretches(&path.items).pop() else { return Plan::All };
        let mut window: Vec<u8> = stretch.positions.iter().map(|p| p.symbols).collect();
        let missing = WIDTH.saturating_sub(window.len());
        if missing > PAD - stretch.edges[usize::from(!back)] {
            return Plan::All;
        }
        if back {
            window.splice(0..0, std::iter::repeat_n(0xFF, missing));
            window.drain(..window.len() - WIDTH);
        } else {
            window.extend(std::iter::repeat_n(0xFF, missing));
            window.truncate(WIDTH);
        }
        if !has_digit(&window) {
            return Plan::All;
        }
        found.push(window);
    }
    found.sort_unstable();
    found.dedup();
    let total: usize = found.iter().map(|w| cost(w)).sum();
    if total > MAX_GROUP.min(*budget) {
        return Plan::All;
    }
    *budget -= total;
    or(found.iter().flat_map(|w| spell(w)))
}

/// Every one of `before` followed by every way through `hir`, or `None` if they are too many.
fn paths(hir: &Hir, back: bool, before: Vec<Path>) -> Option<Vec<Path>> {
    let add = |mut before: Vec<Path>, item: Item| {
        for path in before.iter_mut().filter(|p| !p.closed) {
            match &item {
                Item::Break => path.closed = true,
                item => {
                    path.positions += usize::from(matches!(item, Item::Position(_)));
                    path.items.push(item.clone());
                    path.closed = path.positions == WIDTH;
                }
            }
        }
        before
    };
    let out = match hir.kind() {
        HirKind::Capture(capture) => paths(&capture.sub, back, before)?,
        HirKind::Concat(parts) => {
            let mut now = before;
            let mut parts: Vec<&Hir> = parts.iter().collect();
            if back {
                parts.reverse();
            }
            for part in parts {
                now = paths(part, back, now)?;
            }
            now
        }
        HirKind::Alternation(branches) => {
            let mut out = Vec::new();
            for branch in branches {
                out.extend(paths(branch, back, before.clone())?);
                if out.len() > MAX_PATHS {
                    return None;
                }
            }
            out
        }
        HirKind::Repetition(rep) => {
            let (mut out, mut now) = (Vec::new(), before);
            // A copy may consume nothing, so they are counted; more than these fill any window.
            for copies in 0..=rep.max.unwrap_or(u32::MAX).min(rep.min.max(WIDTH as u32)) {
                if copies > 0 {
                    now = paths(&rep.sub, back, now)?;
                }
                if copies >= rep.min {
                    out.extend(now.iter().cloned());
                } else {
                    // Those that are full need no more copies.
                    let (full, open): (Vec<_>, Vec<_>) = now.into_iter().partition(|p| p.closed);
                    out.extend(full);
                    now = open;
                }
                now.retain(|p| !p.closed);
                if now.is_empty() {
                    break;
                }
                if out.len() > MAX_PATHS {
                    return None;
                }
            }
            out
        }
        // One position or a few, or an edge.
        _ => {
            let mut items = Vec::new();
            read(hir, &mut items);
            if back {
                items.reverse();
            }
            items.into_iter().fold(before, add)
        }
    };
    (out.len() <= MAX_PATHS).then_some(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn no_digit_is_taken_for_a_letter() {
        for c in DECIMAL.ranges().iter().flat_map(|r| r.start()..=r.end()) {
            assert!(may_be_digit(c.encode_utf8(&mut [0; 4]).as_bytes()[0]), "{c:?}");
        }
    }

    #[test]
    fn vowels_are_found_in_any_case() {
        let runs = |text: &str| {
            let (mut grams, mut scratch) = (Vec::new(), crate::Scratch::default());
            crate::doc_grams(text.as_bytes(), &mut scratch, &mut grams);
            grams.retain(|g| *g & !0xFF == RUN | Gram::from(VOWELS) << 8);
            grams
        };
        assert_eq!(runs("a queue of obvious ideas"), [run_gram(VOWELS, 4)]);
        assert_eq!(runs("xaEiOua"), [4, 5, 6].map(|l| run_gram(VOWELS, l)));
        assert!(runs("aei\noua ae iou").is_empty());
    }

    #[test]
    fn a_run_is_found_wherever_it_is() {
        // Every kind, just long enough, within a word of any length.
        for (run, kind) in [("7", DIGITS), ("a", HEX), ("7", HEX), ("z", ALNUM), ("Q", CAPITALS)] {
            for &level in RUNS.iter().find(|r| r.0 == kind).unwrap().1 {
                for (before, after) in (0..24).flat_map(|b| (0..24).map(move |a| (b, a))) {
                    let filler = if kind == ALNUM { "_" } else { "x" };
                    let line = [filler.repeat(before), run.repeat(level as usize), filler.repeat(after)].concat();
                    let mut found = Vec::new();
                    line_shapes(line.as_bytes(), |gram| found.push(gram));
                    assert!(found.contains(&run_gram(kind, level)), "{line:?}");
                    let longer = RUNS.iter().find(|r| r.0 == kind).unwrap().1.iter().find(|&&l| l > level);
                    assert!(longer.is_none_or(|&l| !found.contains(&run_gram(kind, l))), "{line:?}");
                }
            }
        }
    }
}
