//! From a regular expression to the grams every matching line has.
//!
//! Russ Cox's method (<https://swtch.com/~rsc/regexp/regexp4.html>) over folded strings: for each
//! subexpression, either the exact set of strings it matches, or sets of possible prefixes and
//! suffixes, plus the requirement already established.

use crate::fold::fold_char;
use crate::shapes::shapes;
use crate::windows::windows;
use crate::{Gram, Plan, fold, text_grams};
use regex_syntax::hir::{Class, Hir, HirKind};

/// Most strings kept in a set.
const MAX_SET: usize = 64;
/// Most bytes kept in an exact set.
const MAX_EXACT_BYTES: usize = 4096;
/// Most characters a class may have to be spelled out.
const MAX_CLASS_CHARS: u32 = 64;
/// Most distinct folded bytes a class may have to be spelled out.
const MAX_CLASS_BYTES: usize = 16;
/// Context a trigram can take from one side of a boundary.
const CONTEXT: usize = 2;
/// Most copies of a repeated expression that are spelled out.
const MAX_COPIES: u32 = 8;

/// Folded strings, sorted and unique.
type Set = Vec<Vec<u8>>;

#[derive(Clone)]
struct Info {
    /// Every string the expression can match, when known. An empty set matches nothing.
    exact: Option<Set>,
    /// When not exact: every match starts with one of these and ends with one of those.
    prefix: Set,
    suffix: Set,
    /// Holds for every match.
    plan: Plan,
}

impl Info {
    fn exact(set: Set) -> Info {
        Info {
            exact: Some(set),
            prefix: Vec::new(),
            suffix: Vec::new(),
            plan: Plan::All,
        }
    }

    fn empty() -> Info {
        Info::exact(vec![Vec::new()])
    }

    fn unknown() -> Info {
        Info {
            exact: None,
            prefix: vec![Vec::new()],
            suffix: vec![Vec::new()],
            plan: Plan::All,
        }
    }

    fn prefixes(&self) -> &Set {
        self.exact.as_ref().unwrap_or(&self.prefix)
    }

    fn suffixes(&self) -> &Set {
        self.exact.as_ref().unwrap_or(&self.suffix)
    }
}

/// What every line matched by `hir` must contain.
pub fn plan(hir: &Hir) -> Plan {
    let info = analyze(hir);
    and([conclude(&info), windows(hir), shapes(hir)])
}

/// For several patterns of which any may match.
pub fn union_plans(plans: impl IntoIterator<Item = Plan>) -> Plan {
    or(plans)
}

/// The whole requirement of an expression, its string sets included.
fn conclude(info: &Info) -> Plan {
    let sets = match &info.exact {
        Some(set) => require(set),
        None => and([require(&info.prefix), require(&info.suffix)]),
    };
    and([info.plan.clone(), sets])
}

/// The text has one of these strings.
fn require(set: &Set) -> Plan {
    or(set
        .iter()
        .map(|s| and(text_grams(s).into_iter().map(Plan::Gram))))
}

fn analyze(hir: &Hir) -> Info {
    match hir.kind() {
        // Assertions consume nothing.
        HirKind::Empty | HirKind::Look(_) => Info::empty(),
        HirKind::Literal(literal) => match std::str::from_utf8(&literal.0) {
            Ok(_) => {
                let mut folded = Vec::new();
                fold(&literal.0, &mut folded);
                Info::exact(vec![folded])
            }
            // Part of a character: its fold is not known.
            Err(_) => Info::unknown(),
        },
        HirKind::Class(class) => class_info(class),
        HirKind::Capture(capture) => analyze(&capture.sub),
        HirKind::Repetition(rep) => {
            if rep.max == Some(0) {
                return Info::empty();
            }
            if rep.min == 0 {
                let mut sub = analyze(&rep.sub);
                return match (rep.max, sub.exact.take()) {
                    // `x?` over known strings is still a known set.
                    (Some(1), Some(mut set)) if set.len() < MAX_SET => {
                        set.push(Vec::new());
                        normalize(&mut set);
                        Info::exact(set)
                    }
                    _ => Info::unknown(),
                };
            }
            let sub = analyze(&rep.sub);
            let copies = rep.min.min(MAX_COPIES);
            let mut info = sub.clone();
            for _ in 1..copies {
                info = concat(info, sub.clone());
            }
            // More copies may follow: the first `copies` still start the match and the last
            // ones still end it.
            if rep.max != Some(copies)
                && let Some(set) = info.exact.take()
            {
                info.plan = and([info.plan, require(&set)]);
                info.prefix = trim(set.clone(), Side::Front);
                info.suffix = trim(set, Side::Back);
            }
            info
        }
        HirKind::Concat(parts) => parts.iter().fold(Info::empty(), |acc, part| {
            concat(acc, analyze(part))
        }),
        HirKind::Alternation(branches) => alternate(branches.iter().map(|b| analyze(b)).collect(),
        ),
    }
}

fn class_info(class: &Class) -> Info {
    let mut bytes = Vec::new();
    match class {
        Class::Unicode(class) => {
            let chars: u32 = class
                .ranges()
                .iter()
                .map(|r| u32::from(r.end()) - u32::from(r.start()) + 1)
                .fold(0, u32::saturating_add);
            if chars > MAX_CLASS_CHARS {
                return Info::unknown();
            }
            for range in class.ranges() {
                bytes.extend((range.start()..=range.end()).map(fold_char));
            }
        }
        Class::Bytes(class) => {
            // A byte above ASCII is part of a character, whose fold is not known.
            if !class.is_ascii() {
                return Info::unknown();
            }
            for range in class.ranges() {
                bytes.extend((range.start()..=range.end()).map(|b| b.to_ascii_lowercase()));
            }
        }
    }
    bytes.sort_unstable();
    bytes.dedup();
    if bytes.len() > MAX_CLASS_BYTES {
        return Info::unknown();
    }
    Info::exact(bytes.into_iter().map(|b| vec![b]).collect())
}

fn concat(a: Info, b: Info) -> Info {
    if let (Some(x), Some(y)) = (&a.exact, &b.exact)
        && let Some(set) = cross(x, y)
        && set.iter().map(Vec::len).sum::<usize>() <= MAX_EXACT_BYTES
    {
        return Info {
            exact: Some(set),
            plan: and([a.plan, b.plan]),
            prefix: Vec::new(),
            suffix: Vec::new(),
        };
    }
    let mut needs = vec![a.plan.clone(), b.plan.clone()];
    // Exact sets are about to be cut down: keep what they ask for.
    needs.extend(
        [&a, &b]
            .iter()
            .filter_map(|i| i.exact.as_ref())
            .map(|s| require(s)),
    );
    // Grams across the boundary.
    let tail = trim(a.suffixes().clone(), Side::Back);
    let head = trim(b.prefixes().clone(), Side::Front);
    if let Some(across) = cross(&tail, &head) {
        needs.push(require(&across));
    }
    let suffix = match &b.exact {
        Some(y) => cross(a.suffixes(), y).unwrap_or_else(|| y.clone()),
        None => b.suffix.clone(),
    };
    let prefix = match &a.exact {
        Some(x) => cross(x, b.prefixes()).unwrap_or_else(|| x.clone()),
        None => a.prefix,
    };
    // A long prefix or suffix is required whole before it is trimmed to its context.
    needs.push(require(&prefix));
    needs.push(require(&suffix));
    Info {
        exact: None,
        prefix: trim(prefix, Side::Front),
        suffix: trim(suffix, Side::Back),
        plan: and(needs),
    }
}

fn alternate(branches: Vec<Info>) -> Info {
    if branches.iter().all(|b| b.exact.is_some()) {
        let mut set: Set = branches.iter().flat_map(|b| b.prefixes().clone()).collect();
        normalize(&mut set);
        if set.len() <= MAX_SET && set.iter().map(Vec::len).sum::<usize>() <= MAX_EXACT_BYTES {
            let plan = or(branches.into_iter().map(|b| b.plan));
            return Info {
                exact: Some(set),
                prefix: Vec::new(),
                suffix: Vec::new(),
                plan,
            };
        }
    }
    let prefix = branches.iter().flat_map(|b| b.prefixes().clone()).collect();
    let suffix = branches.iter().flat_map(|b| b.suffixes().clone()).collect();
    Info {
        exact: None,
        prefix: trim(prefix, Side::Front),
        suffix: trim(suffix, Side::Back),
        plan: or(branches.iter().map(|b| conclude(b))),
    }
}

/// Every string of `a` followed by every string of `b`, unless there are too many.
fn cross(a: &Set, b: &Set) -> Option<Set> {
    if a.len() * b.len() > MAX_SET {
        return None;
    }
    let mut set: Set = a
        .iter()
        .flat_map(|x| b.iter().map(move |y| [x.as_slice(), y].concat()))
        .collect();
    normalize(&mut set);
    Some(set)
}

fn normalize(set: &mut Set) {
    set.sort_unstable();
    set.dedup();
}

#[derive(Clone, Copy)]
enum Side {
    Front,
    Back,
}

/// Cuts prefixes (`Front`) or suffixes (`Back`) down to the context that matters, and shorter
/// still while there are too many. A shorter prefix or suffix is still true.
fn trim(mut set: Set, side: Side) -> Set {
    let mut keep = CONTEXT;
    loop {
        for s in &mut set {
            if s.len() > keep {
                match side {
                    Side::Front => s.truncate(keep),
                    Side::Back => drop(s.drain(..s.len() - keep)),
                }
            }
        }
        normalize(&mut set);
        if set.len() <= MAX_SET {
            return set;
        }
        // At zero every string is empty, so this ends.
        keep -= 1;
    }
}

/// All of `plans`, simplified. Grams come first, then the rest from the smallest.
pub(crate) fn and(plans: impl IntoIterator<Item = Plan>) -> Plan {
    let mut parts = Parts::default();
    for plan in plans {
        match plan {
            Plan::All => {}
            Plan::Nothing => return Plan::Nothing,
            Plan::And(inner) => inner.into_iter().for_each(|p| parts.push(p)),
            other => parts.push(other),
        }
    }
    let mut out = parts.finish();
    match out.len() {
        0 => Plan::All,
        1 => out.remove(0),
        _ => Plan::And(out),
    }
}

/// Any of `plans`, simplified.
pub(crate) fn or(plans: impl IntoIterator<Item = Plan>) -> Plan {
    let mut parts = Parts::default();
    for plan in plans {
        match plan {
            Plan::Nothing => {}
            Plan::All => return Plan::All,
            Plan::Or(inner) => inner.into_iter().for_each(|p| parts.push(p)),
            other => parts.push(other),
        }
    }
    let mut out = parts.finish();
    match out.len() {
        0 => Plan::Nothing,
        1 => out.remove(0),
        _ => Plan::Or(out),
    }
}

/// The children of a node without repeats. Grams are kept apart: there may be thousands.
#[derive(Default)]
struct Parts {
    grams: Vec<Gram>,
    nodes: Vec<Plan>,
}

impl Parts {
    fn push(&mut self, plan: Plan) {
        match plan {
            Plan::Gram(gram) => self.grams.push(gram),
            node if !self.nodes.contains(&node) => self.nodes.push(node),
            _ => {}
        }
    }

    fn finish(mut self) -> Vec<Plan> {
        self.grams.sort_unstable();
        self.grams.dedup();
        self.nodes.sort_by_cached_key(Plan::gram_count);
        let grams = self.grams.into_iter().map(Plan::Gram);
        grams.chain(self.nodes).collect()
    }
}
