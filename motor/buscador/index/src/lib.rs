//! Immutable segments: which documents contain each gram, over the whole history.
//!
//! A document is one distinct content. Documents are numbered by lineage (depth first over "came from"), so the
//! versions of a file are neighbours and a gram that survives them is a single run.
//!
//! An index is a stack of segments, oldest first. Each one holds the documents that first appear in its changes,
//! numbered after those below it. Lives are what changes over time, and a segment is never rewritten, so a delta
//! holds: the lives opened in its changes (of its own documents or of older ones, by global number) and "closes"
//! (path, last change) for lives that were open below it. Readers apply the closes; `merge` folds them in.
//!
//! Postings of text grams point to units: documents, or chunks of the big ones (see `units.rs`).
//!
//! Definitions are terms of the same dictionary: trigrams and shapes leave the top bit of a `Gram` free, so it marks "this
//! document defines the name hashed in the other 31". They are runs like any other gram. Where each definition is
//! within its content is kept per document (`Index::places`), so that asking does not parse. A segment marks which
//! documents have them, and they can come later than the text (`add_definitions`). By default only the contents
//! at the tip and those that enter afterwards get them; all of history is `BuildOptions::definitions_history`.
//! `definition_candidates` covers the rest by text, so nothing is missed (an old content that comes back to the tip
//! is among them until the next `add_definitions`, since `add` only writes the new ones). The coverage, and so the bytes of a
//! segment, depend on when it was made: merging keeps it.
//!
//! Memory: a content is read whole (the source has no streaming). A change that brings a file of tens of MB costs
//! about twice its size on top: 76 MB were measured for adding one of 36 MB, against a few MB usually. Accepted
//! as rare.
//!
//! Every file is written aside and renamed into place, so a killed writer leaves the old index or the new one. A
//! project's directory is a `Shelf`: it says which segments are in use and what they index. One writer at a time.

mod alloc;
mod build;
mod codec;
mod definitions;
mod delta;
mod file;
mod later;
mod lineage;
pub mod low;
mod merge;
mod query;
mod segment;
mod shelf;
mod units;
mod writer;

pub use alloc::return_freed_memory;
pub use build::{BuildOptions, add, build};
pub use codec::Damaged;
pub use definitions::{Definitions, Place, Worker, definition_term};
pub use later::{Budget, Progress, add_definitions};
pub use merge::merge;
pub use query::{DefinitionCandidates, Hit, Index, Life, Matches, SKIP};
pub use shelf::{Identity, Shelf, State};
pub use units::{chunk_ends, chunks};
