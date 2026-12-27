//! A memory mapped file whose every byte is checked the first time it is read.
//!
//! Layout: the data, one checksum per 4 KB page of data, one checksum per 4 KB page of those checksums, and a
//! fixed footer. Opening reads the footer and the last table only (16 bytes per MB of data is all that is
//! proportional to the size); the rest is verified as queries touch it.

use std::fs::File;
use std::io::{BufWriter, Read, Write};
use std::os::fd::AsRawFd;
use std::path::Path;
use std::sync::atomic::{AtomicU64, Ordering};

use anyhow::{Context, Result, bail};

use crate::codec::{damaged, u64_at};

const PAGE: usize = 4096;
pub(crate) const FORMAT: u32 = 5;
const MAGIC: &[u8; 8] = b"JFINDIX7";
/// Footer: data length, checksum of the top table, checksum of those 16 bytes plus the magic, magic.
const FOOTER: usize = 32;

fn sum(bytes: &[u8]) -> u64 {
    u64::from_le_bytes(blake3::hash(bytes).as_bytes()[..8].try_into().unwrap())
}

fn sums_len(len: usize) -> usize {
    len.div_ceil(PAGE) * 8
}

pub struct Checked {
    ptr: *const u8,
    map_len: usize,
    data_len: usize,
    table_at: usize,
    top_at: usize,
    seen_data: Vec<AtomicU64>,
    seen_table: Vec<AtomicU64>,
}

// The mapping is read only and lives as long as the struct.
unsafe impl Send for Checked {}
unsafe impl Sync for Checked {}

impl Drop for Checked {
    fn drop(&mut self) {
        unsafe { libc::munmap(self.ptr as *mut libc::c_void, self.map_len) };
    }
}

impl Checked {
    pub fn open(path: &Path) -> Result<Checked> {
        let file = File::open(path).with_context(|| format!("open {}", path.display()))?;
        let map_len = usize::try_from(file.metadata()?.len())?;
        if map_len < FOOTER {
            return Err(damaged());
        }
        let ptr = unsafe {
            libc::mmap(std::ptr::null_mut(), map_len, libc::PROT_READ, libc::MAP_PRIVATE, file.as_raw_fd(), 0)
        };
        if ptr == libc::MAP_FAILED {
            bail!("mmap {}: {}", path.display(), std::io::Error::last_os_error());
        }
        let mut c = Checked {
            ptr: ptr as *const u8,
            map_len,
            data_len: 0,
            table_at: 0,
            top_at: 0,
            seen_data: Vec::new(),
            seen_table: Vec::new(),
        };
        let foot = &c.all()[map_len - FOOTER..];
        if &foot[24..] != MAGIC || u64_at(foot, 16)? != sum(&foot[..16]) {
            return Err(damaged());
        }
        let data_len = usize::try_from(u64_at(foot, 0)?)?;
        let top_sum = u64_at(foot, 8)?;
        if data_len > map_len {
            return Err(damaged());
        }
        let table_len = sums_len(data_len);
        let top_len = sums_len(table_len);
        if data_len.checked_add(table_len + top_len + FOOTER) != Some(map_len) {
            return Err(damaged());
        }
        (c.data_len, c.table_at, c.top_at) = (data_len, data_len, data_len + table_len);
        if sum(&c.all()[c.top_at..c.top_at + top_len]) != top_sum {
            return Err(damaged());
        }
        let bits = |pages: usize| (0..pages.div_ceil(64)).map(|_| AtomicU64::new(0)).collect();
        c.seen_data = bits(data_len.div_ceil(PAGE));
        c.seen_table = bits(table_len.div_ceil(PAGE));
        Ok(c)
    }

    fn all(&self) -> &[u8] {
        unsafe { std::slice::from_raw_parts(self.ptr, self.map_len) }
    }

    pub fn len(&self) -> usize {
        self.data_len
    }

    /// `len` bytes of data at `at`, verified.
    #[inline]
    pub fn get(&self, at: usize, len: usize) -> Result<&[u8]> {
        let end = at.checked_add(len).filter(|&e| e <= self.data_len).ok_or_else(damaged)?;
        if len > 0 {
            for page in at / PAGE..=(end - 1) / PAGE {
                // Nearly every read is of a page already seen.
                if self.seen_data[page / 64].load(Ordering::Relaxed) & (1 << (page % 64)) == 0 {
                    self.check(page)?;
                }
            }
        }
        Ok(&self.all()[at..end])
    }

    #[cold]
    fn check(&self, page: usize) -> Result<()> {
        let (word, bit) = (page / 64, 1u64 << (page % 64));
        let table_page = page * 8 / PAGE;
        let (tw, tb) = (table_page / 64, 1u64 << (table_page % 64));
        if self.seen_table[tw].load(Ordering::Relaxed) & tb == 0 {
            let from = self.table_at + table_page * PAGE;
            let to = (from + PAGE).min(self.top_at);
            if sum(&self.all()[from..to]) != u64_at(self.all(), self.top_at + table_page * 8)? {
                return Err(damaged());
            }
            self.seen_table[tw].fetch_or(tb, Ordering::Relaxed);
        }
        let from = page * PAGE;
        let to = (from + PAGE).min(self.data_len);
        if sum(&self.all()[from..to]) != u64_at(self.all(), self.table_at + page * 8)? {
            return Err(damaged());
        }
        self.seen_data[word].fetch_or(bit, Ordering::Relaxed);
        Ok(())
    }

    /// Checks the whole file.
    pub fn verify(&self) -> Result<()> {
        self.get(0, self.data_len)?;
        Ok(())
    }
}

/// Writes data and, on `finish`, its checksums.
pub struct CheckedWriter {
    out: BufWriter<File>,
    page: Vec<u8>,
    sums: Vec<u8>,
    len: u64,
}

impl CheckedWriter {
    pub fn create(path: &Path) -> Result<CheckedWriter> {
        let file = File::create(path).with_context(|| format!("create {}", path.display()))?;
        Ok(CheckedWriter { out: BufWriter::new(file), page: Vec::with_capacity(PAGE), sums: Vec::new(), len: 0 })
    }

    pub fn write(&mut self, mut bytes: &[u8]) -> Result<()> {
        self.out.write_all(bytes)?;
        self.len += bytes.len() as u64;
        while !bytes.is_empty() {
            let n = (PAGE - self.page.len()).min(bytes.len());
            self.page.extend_from_slice(&bytes[..n]);
            bytes = &bytes[n..];
            if self.page.len() == PAGE {
                self.sums.extend_from_slice(&sum(&self.page).to_le_bytes());
                self.page.clear();
            }
        }
        Ok(())
    }

    /// Appends a whole file.
    pub fn copy(&mut self, from: &Path) -> Result<()> {
        let mut file = File::open(from)?;
        let mut buf = vec![0; 1 << 16];
        loop {
            let n = file.read(&mut buf)?;
            if n == 0 {
                return Ok(());
            }
            self.write(&buf[..n])?;
        }
    }

    pub fn finish(mut self) -> Result<()> {
        if !self.page.is_empty() {
            self.sums.extend_from_slice(&sum(&self.page).to_le_bytes());
        }
        let top: Vec<u8> = self.sums.chunks(PAGE).flat_map(|c| sum(c).to_le_bytes()).collect();
        self.out.write_all(&self.sums)?;
        self.out.write_all(&top)?;
        let mut foot = Vec::with_capacity(FOOTER);
        foot.extend_from_slice(&self.len.to_le_bytes());
        foot.extend_from_slice(&sum(&top).to_le_bytes());
        let check = sum(&foot);
        foot.extend_from_slice(&check.to_le_bytes());
        foot.extend_from_slice(MAGIC);
        self.out.write_all(&foot)?;
        self.out.flush()?;
        self.out.get_ref().sync_data()?;
        Ok(())
    }
}
