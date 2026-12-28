//! "This document defines X" as a term of the dictionary.

use anyhow::{Result, ensure};
use find_grams::{Gram, fold};

use crate::codec::{Reader, damaged, put};

/// Set in every definition term and in no gram of the text.
pub(crate) const DEFINITION: Gram = 1 << 31;

/// The term of the definitions of `name`, without regard to case. Names that collide only add candidates.
pub fn definition_term(name: &[u8]) -> Gram {
    let mut folded = Vec::with_capacity(name.len());
    fold(name, &mut folded);
    let h = blake3::hash(&folded);
    DEFINITION | u32::from_le_bytes(h.as_bytes()[..4].try_into().unwrap())
}

/// One definition within a content.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Place {
    /// The bytes of the name.
    pub at: u32,
    pub len: u32,
    /// From 1.
    pub first_line: u32,
    pub last_line: u32,
    /// Means something only to the extractor: the index keeps it.
    pub kind: u8,
}

/// Gets `(path, content, places)`. An error is not about the content: nothing is written, and it is to be tried again.
pub type Worker<'a> = Box<dyn FnMut(&str, &[u8], &mut Vec<Place>) -> Result<()> + 'a>;

/// Finds what a content defines. The index does not know how: the caller brings the parser.
pub trait Definitions: Sync {
    /// Between 1 and 2^24 - 1. Segments only go together with the same one: change it when results can change.
    fn version(&self) -> u32;

    /// A worker for one thread, so that it can keep its parser. It gets the path where the content first
    /// appeared (the only one it is analysed as) and adds a `Place` per definition, in the order `Index::places`
    /// is to give them. The same input must give the same places: no time limits that a loaded machine could hit.
    /// The term of a definition is that of the bytes of its name (as lossy UTF-8).
    fn worker(&self) -> Worker<'_>;
}

/// The terms of one document, sorted and without repeats, and its places as they are written.
pub(crate) fn analyse(define: &mut Worker<'_>, path: &str, content: &[u8]) -> Result<(Vec<Gram>, Box<[u8]>)> {
    let mut places = Vec::new();
    define(path, content, &mut places)?;
    let mut terms = Vec::with_capacity(places.len());
    for p in &places {
        let name = p.at.checked_add(p.len).and_then(|end| content.get(p.at as usize..end as usize));
        ensure!(name.is_some() && 1 <= p.first_line && p.first_line <= p.last_line, "a definition that cannot be");
        terms.push(definition_term(String::from_utf8_lossy(name.unwrap_or_default()).as_bytes()));
    }
    terms.sort_unstable();
    terms.dedup();
    Ok((terms, encode_places(&places)))
}

fn zigzag(v: i64) -> u64 {
    ((v << 1) ^ (v >> 63)) as u64
}

fn unzigzag(v: u64) -> i64 {
    (v >> 1) as i64 ^ -((v & 1) as i64)
}

/// Per place: position and first line as differences with the previous one, length, lines after the first, kind.
fn encode_places(places: &[Place]) -> Box<[u8]> {
    let mut out = Vec::new();
    let (mut at, mut line) = (0i64, 0i64);
    for p in places {
        put(&mut out, zigzag(i64::from(p.at) - at));
        put(&mut out, u64::from(p.len));
        put(&mut out, zigzag(i64::from(p.first_line) - line));
        put(&mut out, u64::from(p.last_line - p.first_line));
        out.push(p.kind);
        (at, line) = (i64::from(p.at), i64::from(p.first_line));
    }
    out.into_boxed_slice()
}

/// The places of a content of `size` bytes.
pub(crate) fn decode_places(bytes: &[u8], size: u64) -> Result<Vec<Place>> {
    let mut r = Reader::new(bytes);
    let mut out = Vec::new();
    let (mut at, mut line) = (0i64, 0i64);
    let small = |v: i64| u32::try_from(v).map_err(|_| damaged());
    while !r.is_empty() {
        at = at.checked_add(unzigzag(r.varint()?)).ok_or_else(damaged)?;
        let len = r.u32v()?;
        line = line.checked_add(unzigzag(r.varint()?)).ok_or_else(damaged)?;
        let (start, first_line) = (small(at)?, small(line)?);
        let last_line = first_line.checked_add(r.u32v()?).ok_or_else(damaged)?;
        let kind = r.bytes(1)?[0];
        if first_line == 0 || u64::from(start) + u64::from(len) > size {
            return Err(damaged());
        }
        out.push(Place { at: start, len, first_line, last_line, kind });
    }
    Ok(out)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn places_that_cannot_be_are_damage() {
        let places = [
            Place { at: 900, len: 3, first_line: 70, last_line: 300, kind: 200 },
            Place { at: 4, len: 0, first_line: 2, last_line: 2, kind: 0 },
        ];
        let bytes = encode_places(&places);
        assert_eq!(decode_places(&bytes, 903).unwrap(), places);
        let bad: [(&[u8], u64); 6] = [
            // A name past the content, and one before it.
            (&bytes[..], 902),
            (&[1, 0, 2, 0, 0], 10),
            // Line 0, and a last line that does not fit.
            (&[0, 0, 0, 0, 0], 10),
            (&[0, 0, 2, 0xff, 0xff, 0xff, 0xff, 0x0f, 0], 10),
            // Cut short.
            (&bytes[..bytes.len() - 1], 903),
            (&[0x80], 10),
        ];
        for (bytes, size) in bad {
            assert!(decode_places(bytes, size).is_err_and(|e| e.is::<crate::Damaged>()), "{bytes:?}");
        }
    }
}
