//! Trigrams of a document and of a literal.

use crate::shapes::{WIDTH, WINDOW, line_shapes, vowel_runs};
use crate::{Gram, fold};

/// Buffers reused from one document to the next.
#[derive(Default)]
pub struct Scratch {
    folded: Vec<u8>,
    /// One bit per possible trigram (2 MB). All zero between calls.
    seen: Vec<u64>,
    /// The same for the windows of shapes.
    shapes: Vec<u64>,
    /// Runs, of which there are a few.
    runs: Vec<Gram>,
}

/// Calls `emit` for every trigram of one line, repeats included.
#[inline]
fn line_grams(line: &[u8], mut emit: impl FnMut(Gram)) {
    for w in line.windows(3) {
        emit(u32::from_be_bytes([0, w[0], w[1], w[2]]));
    }
}

/// Replaces `out` with the trigrams and the shapes of the document: unique and sorted. None contains `\n`.
pub fn doc_grams(content: &[u8], scratch: &mut Scratch, out: &mut Vec<Gram>) {
    gram_set(content, scratch, out);
    out.sort_unstable();
}

/// What `doc_grams` gives, in no order. The grams of a text are those of its lines, cut at `\n`, put together.
pub fn gram_set(content: &[u8], scratch: &mut Scratch, out: &mut Vec<Gram>) {
    out.clear();
    let Scratch { folded, seen, shapes, runs } = scratch;
    fold(content, folded);
    seen.resize(1 << (24 - 6), 0);
    for line in folded.split(|&b| b == b'\n') {
        line_grams(line, |gram| {
            let word = &mut seen[(gram >> 6) as usize];
            let bit = 1u64 << (gram & 63);
            if *word & bit == 0 {
                *word |= bit;
                out.push(gram);
            }
        });
    }
    for &gram in out.iter() {
        seen[(gram >> 6) as usize] = 0;
    }
    let trigrams = out.len();
    vowel_runs(folded, out, runs);
    shapes.resize(1 << (3 * WIDTH - 6), 0);
    // A lone `\r` ends a line too.
    for line in content.split(|&b| b == b'\n' || b == b'\r') {
        line_shapes(line, |gram| {
            if gram & WINDOW == 0 {
                if !runs.contains(&gram) {
                    runs.push(gram);
                }
                return;
            }
            let code = gram ^ WINDOW;
            let word = &mut shapes[(code >> 6) as usize];
            let bit = 1u64 << (code & 63);
            if *word & bit == 0 {
                *word |= bit;
                out.push(gram);
            }
        });
    }
    for &gram in &out[trigrams..] {
        shapes[((gram ^ WINDOW) >> 6) as usize] = 0;
    }
    out.append(runs);
}

/// All the trigrams of an already folded literal, unique and sorted. Empty if it is too short.
/// Every one of them is among the document trigrams of any line that contains the literal.
pub fn text_grams(folded: &[u8]) -> Vec<Gram> {
    let mut out = Vec::new();
    for line in folded.split(|&b| b == b'\n') {
        line_grams(line, |gram| out.push(gram));
    }
    out.sort_unstable();
    out.dedup();
    out
}
