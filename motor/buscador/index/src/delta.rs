//! The grams of versions in a row, looking only at the lines that change from one to the next.
//!
//! The grams of a text are those of its lines put together. So for each strand (units in a row, see
//! `units.rs`) it keeps how many copies of each line the last version has, and how many distinct lines hold
//! each gram. A gram is in the units from the one where that count left zero to the one where it came back.

use std::collections::HashMap;
use std::hash::{BuildHasherDefault, Hasher};

use find_grams::{Gram, Scratch, gram_set};

/// How far the next line in common is looked for. Missing it only costs time.
const LOOK: usize = 32;

/// A gram in the units `start..start + len`.
#[derive(Debug, Clone, Copy, Default)]
pub(crate) struct Span {
    pub gram: Gram,
    pub start: u32,
    pub len: u32,
}

#[derive(Default)]
struct Mix(u64);

impl Hasher for Mix {
    fn finish(&self) -> u64 {
        self.0 ^ self.0 >> 32
    }
    fn write(&mut self, _: &[u8]) {
        unreachable!("only grams are hashed");
    }
    fn write_u32(&mut self, v: u32) {
        self.0 = u64::from(v).wrapping_mul(0x9E37_79B9_7F4A_7C15);
    }
}

#[derive(Default)]
struct Strand {
    /// The unit that comes after the last one seen.
    next: u32,
    /// The last version.
    content: Vec<u8>,
    held: Held,
}

/// What the lines of the last version hold.
#[derive(Default)]
struct Held {
    /// Copies of each line.
    lines: HashMap<Box<[u8]>, u32>,
    /// For each gram, the distinct lines with it and the unit since which there is one.
    grams: HashMap<Gram, (u32, u32), BuildHasherDefault<Mix>>,
    /// The grams of one line.
    line: Vec<Gram>,
}

impl Held {
    fn add(&mut self, line: &[u8], unit: u32, scratch: &mut Scratch) {
        if let Some(copies) = self.lines.get_mut(line) {
            *copies += 1;
            return;
        }
        self.lines.insert(line.into(), 1);
        gram_set(line, scratch, &mut self.line);
        for &gram in &self.line {
            self.grams.entry(gram).or_insert((0, unit)).0 += 1;
        }
    }

    fn remove(&mut self, line: &[u8], unit: u32, scratch: &mut Scratch, spans: &mut Vec<Span>) {
        let copies = self.lines.get_mut(line).expect("a line of the last version");
        *copies -= 1;
        if *copies > 0 {
            return;
        }
        self.lines.remove(line);
        gram_set(line, scratch, &mut self.line);
        for &gram in &self.line {
            let (lines, since) = self.grams.get_mut(&gram).expect("a gram of a line held");
            *lines -= 1;
            if *lines == 0 {
                spans.push(Span { gram, start: *since, len: unit - *since });
                self.grams.remove(&gram);
            }
        }
    }
}

/// Lines that have something: an empty one holds no gram.
fn lines(text: &[u8]) -> Vec<&[u8]> {
    text.split(|&b| b == b'\n').filter(|l| !l.is_empty()).collect()
}

/// The parts of `old` and `new` between the whole lines they share at the start and at the end.
fn middles<'a, 'b>(old: &'a [u8], new: &'b [u8]) -> (&'a [u8], &'b [u8]) {
    const STEP: usize = 64;
    let most = old.len().min(new.len());
    let mut head = STEP * old.chunks_exact(STEP).zip(new.chunks_exact(STEP)).take_while(|(a, b)| a == b).count();
    head += old[head..].iter().zip(&new[head..]).take_while(|(a, b)| a == b).count();
    head = old[..head].iter().rposition(|&b| b == b'\n').map_or(0, |at| at + 1);
    let most = most - head;
    let pairs = old.rchunks_exact(STEP).zip(new.rchunks_exact(STEP)).take(most / STEP);
    let mut tail = STEP * pairs.take_while(|(a, b)| a == b).count();
    let rest = old[..old.len() - tail].iter().rev().zip(new[..new.len() - tail].iter().rev());
    tail += rest.take(most - tail).take_while(|(a, b)| a == b).count();
    // It starts after a `\n` that both have.
    let end = &old[old.len() - tail..];
    tail = end.iter().position(|&b| b == b'\n').map_or(0, |at| tail - at - 1);
    (&old[head..old.len() - tail], &new[head..new.len() - tail])
}

/// The lines of `old` that are gone and those of `new` that are new. A line may be in both: only the copies of
/// each matter.
fn changed<'a, 'b>(old: &[&'a [u8]], new: &[&'b [u8]]) -> (Vec<&'a [u8]>, Vec<&'b [u8]>) {
    let (mut gone, mut come) = (Vec::new(), Vec::new());
    let (mut i, mut j) = (0, 0);
    while i < old.len() && j < new.len() {
        if old[i] == new[j] {
            (i, j) = (i + 1, j + 1);
            continue;
        }
        let ahead = (1..=LOOK).find_map(|d| {
            if old.get(i + d) == Some(&new[j]) {
                Some((d, 0))
            } else {
                (new.get(j + d) == Some(&old[i])).then_some((0, d))
            }
        });
        let (out, into) = ahead.unwrap_or((1, 1));
        gone.extend_from_slice(&old[i..i + out]);
        come.extend_from_slice(&new[j..j + into]);
        (i, j) = (i + out, j + into);
    }
    gone.extend_from_slice(&old[i..]);
    come.extend_from_slice(&new[j..]);
    (gone, come)
}

/// The strands of some documents, taken in order.
#[derive(Default)]
pub(crate) struct Delta {
    strands: Vec<Strand>,
    spans: Vec<Span>,
}

impl Delta {
    /// The content of `unit`. The units of a strand come one after the other; any other starts a strand.
    pub fn push(&mut self, unit: u32, content: &[u8], scratch: &mut Scratch) {
        let at = self.strands.iter().position(|s| s.next == unit).unwrap_or_else(|| {
            self.strands.push(Strand::default());
            self.strands.len() - 1
        });
        let strand = &mut self.strands[at];
        let (old, new) = middles(&strand.content, content);
        let (gone, come) = changed(&lines(old), &lines(new));
        // What comes first, so that a gram that stays never drops to zero.
        for line in come {
            strand.held.add(line, unit, scratch);
        }
        for line in gone {
            strand.held.remove(line, unit, scratch, &mut self.spans);
        }
        strand.content.clear();
        strand.content.extend_from_slice(content);
        strand.next = unit + 1;
    }

    /// Every span of what was pushed.
    pub fn finish(mut self) -> Vec<Span> {
        for strand in self.strands {
            let open = strand.held.grams.into_iter();
            self.spans.extend(open.map(|(gram, (_, start))| Span { gram, start, len: strand.next - start }));
        }
        self.spans
    }
}
