//! Varints, posting runs and the order of the little integers on disk.

use anyhow::Result;

/// Appends `v` as LEB128.
pub fn put(out: &mut Vec<u8>, mut v: u64) {
    while v >= 0x80 {
        out.push(v as u8 | 0x80);
        v >>= 7;
    }
    out.push(v as u8);
}

/// The error of a file whose bytes are not the ones written: build the index again (`Shelf::discard`).
#[derive(Debug)]
pub struct Damaged;

impl std::fmt::Display for Damaged {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("damaged index file")
    }
}

impl std::error::Error for Damaged {}

pub fn damaged() -> anyhow::Error {
    Damaged.into()
}

/// A bounds-checked reader: bad data is an error, never a panic.
#[derive(Clone, Copy)]
pub struct Reader<'a> {
    pub buf: &'a [u8],
}

impl<'a> Reader<'a> {
    pub fn new(buf: &'a [u8]) -> Self {
        Reader { buf }
    }

    pub fn is_empty(&self) -> bool {
        self.buf.is_empty()
    }

    #[inline]
    pub fn varint(&mut self) -> Result<u64> {
        // Most are one byte.
        if let Some((&b, rest)) = self.buf.split_first()
            && b < 0x80
        {
            self.buf = rest;
            return Ok(u64::from(b));
        }
        let mut v = 0u64;
        for (i, &b) in self.buf.iter().take(10).enumerate() {
            v |= u64::from(b & 0x7f) << (7 * i);
            if b < 0x80 {
                self.buf = &self.buf[i + 1..];
                return Ok(v);
            }
        }
        Err(damaged())
    }

    pub fn u32v(&mut self) -> Result<u32> {
        u32::try_from(self.varint()?).map_err(|_| damaged())
    }

    pub fn bytes(&mut self, n: usize) -> Result<&'a [u8]> {
        let (head, tail) = self.buf.split_at_checked(n).ok_or_else(damaged)?;
        self.buf = tail;
        Ok(head)
    }
}

pub fn u32_at(buf: &[u8], at: usize) -> Result<u32> {
    let b = buf.get(at..at + 4).ok_or_else(damaged)?;
    Ok(u32::from_le_bytes(b.try_into().unwrap()))
}

pub fn u64_at(buf: &[u8], at: usize) -> Result<u64> {
    let b = buf.get(at..at + 8).ok_or_else(damaged)?;
    Ok(u64::from_le_bytes(b.try_into().unwrap()))
}

/// Consecutive documents `start..end`.
pub type Run = (u32, u32);

/// Adds a run that starts at or after the last one, joining them when they touch.
pub fn push_run(runs: &mut Vec<Run>, (start, end): Run) {
    match runs.last_mut() {
        Some(last) if start <= last.1 => last.1 = last.1.max(end),
        _ => runs.push((start, end)),
    }
}

/// Runs as `(gap << 1 | longer_than_one)` and, if longer, `length - 2`. Ids are relative to `base`.
pub fn put_runs(out: &mut Vec<u8>, base: u32, runs: &[Run]) {
    let mut prev = base;
    for &(s, e) in runs {
        let long = e - s > 1;
        put(out, u64::from(s - prev) << 1 | u64::from(long));
        if long {
            put(out, u64::from(e - s - 2));
        }
        prev = e;
    }
}

/// Decodes runs, refusing anything that leaves `base..limit`.
pub fn get_runs(buf: &[u8], base: u32, limit: u32, out: &mut Vec<Run>) -> Result<()> {
    each_run(buf, base, limit, |run| push_run(out, run))
}

/// Calls `f` with every run as written, in order: one may start where the last ended.
#[inline]
pub fn each_run(buf: &[u8], base: u32, limit: u32, mut f: impl FnMut(Run)) -> Result<()> {
    let mut r = Reader::new(buf);
    let mut prev = u64::from(base);
    while !r.is_empty() {
        let head = r.varint()?;
        let s = prev.checked_add(head >> 1).ok_or_else(damaged)?;
        let n = if head & 1 == 1 { r.varint()?.checked_add(2).ok_or_else(damaged)? } else { 1 };
        let e = s.checked_add(n).ok_or_else(damaged)?;
        if e > u64::from(limit) {
            return Err(damaged());
        }
        f((s as u32, e as u32));
        prev = e;
    }
    Ok(())
}
