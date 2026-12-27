//! Grams spelled out from classes: `[a-z]_[0-9]` asks for any one of 260 trigrams.
//!
//! The expression is read as runs of adjacent positions, each with the folded bytes it may take.
//! Every three adjacent positions with few enough combinations ask for one of their trigrams.

use crate::fold::{fold, fold_char};
use crate::{Plan, and, or};
use regex_syntax::hir::{Class, Hir, HirKind};

/// Most trigrams one window may spell out. Not three hex digits (4096): nearly every file
/// of code has one of those.
const MAX_GROUP: usize = 2000;
/// Most trigrams spelled out in one plan.
const MAX_TOTAL: usize = 12_000;
/// Most folded bytes a position may take.
const MAX_POSITION: usize = 128;
/// Most characters of a class that are folded.
const MAX_CHARS: u32 = 4096;
/// Most items a repetition is unrolled into.
const MAX_ITEMS: usize = 256;

enum Item {
    /// One byte of the folded line, out of these (sorted).
    Position(Vec<u8>),
    /// What comes before and after is not adjacent.
    Break,
    /// One of the branches of an alternation matches.
    Either(Vec<Vec<Item>>),
}

/// What the class windows of `hir` require.
pub(crate) fn windows(hir: &Hir) -> Plan {
    let mut items = Vec::new();
    read(hir, &mut items);
    let mut budget = MAX_TOTAL;
    require(&items, &mut budget)
}

fn read(hir: &Hir, out: &mut Vec<Item>) {
    match hir.kind() {
        // Assertions consume nothing.
        HirKind::Empty | HirKind::Look(_) => {}
        HirKind::Literal(literal) => {
            if std::str::from_utf8(&literal.0).is_err() {
                out.push(Item::Break);
                return;
            }
            let mut folded = Vec::new();
            fold(&literal.0, &mut folded);
            out.extend(folded.into_iter().map(|b| match b {
                b'\n' => Item::Break,
                b => Item::Position(vec![b]),
            }));
        }
        HirKind::Class(class) => out.push(match class_bytes(class) {
            Some(set) => Item::Position(set),
            None => Item::Break,
        }),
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
            // Three copies show every window there is. When there are more, or may be,
            // the first ones follow what precedes and the last ones precede what follows.
            let copies = rep.min.min(3);
            let open = rep.max != Some(copies);
            for side in 0..1 + usize::from(open) {
                if side == 1 {
                    out.push(Item::Break);
                }
                for _ in 0..copies {
                    if out.len() > MAX_ITEMS {
                        out.push(Item::Break);
                        return;
                    }
                    read(&rep.sub, out);
                }
            }
        }
    }
}

/// The folded bytes a class can take, unless they are too many or not known.
fn class_bytes(class: &Class) -> Option<Vec<u8>> {
    let mut seen = [false; 256];
    let mut distinct = 0;
    let mut add = |b: u8| {
        distinct += usize::from(!std::mem::replace(&mut seen[usize::from(b)], true));
        distinct <= MAX_POSITION
    };
    match class {
        Class::Unicode(class) => {
            let mut chars = 0u32;
            for range in class.ranges() {
                for c in range.start()..=range.end() {
                    chars += 1;
                    if chars > MAX_CHARS || !add(fold_char(c)) {
                        return None;
                    }
                }
            }
        }
        Class::Bytes(class) => {
            // A byte above ASCII is part of a character, whose fold is not known.
            if !class.is_ascii() {
                return None;
            }
            for range in class.ranges() {
                for b in range.start()..=range.end() {
                    if !add(b.to_ascii_lowercase()) {
                        return None;
                    }
                }
            }
        }
    }
    // A match stays within a line, but nothing is required across a `\n`.
    if seen[usize::from(b'\n')] {
        return None;
    }
    let set: Vec<u8> = (0..=255).filter(|&b| seen[usize::from(b)]).collect();
    (!set.is_empty()).then_some(set)
}

/// The cheapest windows first, while the budget lasts.
fn require(items: &[Item], budget: &mut usize) -> Plan {
    let mut found: Vec<(usize, [&[u8]; 3])> = items
        .windows(3)
        .filter_map(|w| match w {
            [Item::Position(a), Item::Position(b), Item::Position(c)] => {
                let cost = a.len() * b.len() * c.len();
                (cost <= MAX_GROUP).then_some((cost, [&a[..], &b[..], &c[..]]))
            }
            _ => None,
        })
        .collect();
    found.sort_unstable();
    found.dedup();
    let mut needs = Vec::new();
    for (cost, [a, b, c]) in found {
        if cost > *budget {
            break;
        }
        *budget -= cost;
        let mut grams = Vec::with_capacity(cost);
        for &x in a {
            for &y in b {
                grams.extend(c.iter().map(|&z| Plan::Gram(u32::from_be_bytes([0, x, y, z]))));
            }
        }
        needs.push(or(grams));
    }
    for item in items {
        if let Item::Either(branches) = item {
            let branches: Vec<Plan> = branches
                .iter()
                .map(|b| require(b, budget))
                .collect();
            needs.push(or(branches));
        }
    }
    and(needs)
}
