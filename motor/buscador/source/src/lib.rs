//! What the index needs to know about a project: its changes and its contents. Read only.

mod packs;
mod store;

pub use packs::{PackReader, ReaderScratch};
pub use store::{HasStore, StoreSource};

use anyhow::Result;

/// BLAKE3 of a content.
pub type Hash = [u8; 32];

/// A content bigger than this is not searched.
pub const LARGEST: u64 = 1 << 20;
/// Nor is one with a longer line: it was generated, not written.
const LONGEST_LINE: usize = 20_000;

/// Whether a content is text that is searched: neither binary, nor too big, nor of endless lines.
pub fn is_text(content: &[u8]) -> bool {
    content.len() as u64 <= LARGEST
        && !content.contains(&0)
        && std::str::from_utf8(content).is_ok()
        && no_endless_line(content)
}

fn no_endless_line(content: &[u8]) -> bool {
    // With a `\n` in every half of the limit no line reaches it, and looking for one is much faster than splitting.
    content.chunks_exact(LONGEST_LINE / 2).all(|half| half.contains(&b'\n'))
        || content.split(|&b| b == b'\n').all(|line| line.len() <= LONGEST_LINE)
}

/// What happened to one path in one change. Only regular files; everything else is left out.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct FileChange {
    /// Path from the root of the project.
    pub path: String,
    /// Content before, if the path was already a file.
    pub from: Option<Hash>,
    /// Content after and its size, unless the path was removed.
    pub to: Option<(Hash, u64)>,
}

/// One change of the trunk.
#[derive(Debug, Clone)]
pub struct ChangeInfo {
    /// Its number (`@N`).
    pub id: u32,
    /// Why it was made.
    pub motive: String,
    /// Who made it.
    pub agent: String,
    /// The task it belongs to.
    pub task: String,
    /// When, in milliseconds since the Unix epoch.
    pub time_ms: u64,
}

/// A project whose history can be read.
pub trait Source {
    /// The last change.
    fn tip(&self) -> u32;
    /// Calls `f` with every change in `from..=to`, in order.
    fn changes(&self, from: u32, to: u32, f: &mut dyn FnMut(&ChangeInfo, &[FileChange]) -> Result<()>) -> Result<()>;
    /// One change.
    fn change(&self, id: u32) -> Result<ChangeInfo>;
    /// The regular files of the tree at `@at`, with their content and size.
    fn files(&self, at: u32) -> Result<Vec<(String, Hash, u64)>>;
    /// Identifies the record `@at`: another one, or a history put in the place of this one, has
    /// another fingerprint.
    fn fingerprint(&self, at: u32) -> Result<[u8; 32]>;
    /// The bytes of a content.
    fn read(&self, hash: &Hash) -> Result<Vec<u8>>;
}
