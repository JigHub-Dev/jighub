//! Reading contents with buffers each thread reuses, and how much memory a search may hold.

use anyhow::Result;
use find_source::{HasStore, Hash, ReaderScratch, Source, StoreSource};

/// A source a search can read from.
pub trait Contents: Source + Sync {
    /// Reads into `out`, which each thread keeps with its `scratch`.
    fn read_reusing(&self, hash: &Hash, out: &mut Vec<u8>, scratch: &mut Scratch) -> Result<()> {
        let _ = scratch;
        *out = self.read(hash)?;
        Ok(())
    }

    /// Says that these contents are about to be read, so that they can be on their way.
    fn prefetch(&self, hashes: &mut dyn Iterator<Item = &Hash>) {
        let _ = hashes;
    }
}

impl<P: HasStore> Contents for StoreSource<P> {
    fn prefetch(&self, hashes: &mut dyn Iterator<Item = &Hash>) {
        StoreSource::prefetch(self, hashes);
    }

    fn read_reusing(&self, hash: &Hash, out: &mut Vec<u8>, scratch: &mut Scratch) -> Result<()> {
        let bytes = scratch.base_cache;
        let reader = scratch
            .reader
            .get_or_insert_with(|| ReaderScratch::with_base_cache(bytes));
        self.read_into(hash, out, reader)?;
        // The reader's buffers never shrink: after a big content, start again.
        if out.len() > 1 << 20 {
            scratch.reader = None;
        }
        Ok(())
    }
}

/// What one thread keeps between reads.
pub struct Scratch {
    reader: Option<ReaderScratch>,
    base_cache: usize,
}

/// Memory bounds of a search with `threads` threads, in bytes.
#[derive(Debug, Clone, Copy)]
pub(crate) struct Bounds {
    /// Contents read and not yet written out. A bigger content goes alone.
    pub flying: u64,
    /// Delta bases each thread keeps.
    base_cache: usize,
    /// Lines of contents that are at several paths, kept for the later ones.
    pub kept: usize,
}

impl Bounds {
    pub fn new(threads: usize) -> Bounds {
        let threads = threads.max(1);
        let flying = (threads as u64 * (2 << 20)).clamp(4 << 20, 32 << 20);
        Bounds {
            flying,
            base_cache: ((16 << 20) / threads).clamp(1 << 20, 8 << 20),
            kept: flying as usize / 4,
        }
    }

    pub fn scratch(&self) -> Scratch {
        Scratch {
            reader: None,
            base_cache: self.base_cache,
        }
    }
}

/// Gives back a buffer that a big content grew.
pub(crate) fn shrink(buffer: &mut Vec<u8>) {
    if buffer.capacity() > 1 << 20 {
        *buffer = Vec::new();
    }
}
