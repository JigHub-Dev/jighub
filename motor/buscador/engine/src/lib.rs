//! Search over an index and its source, for one reader. The index only discards contents; every hit
//! is checked against the real text with ripgrep's own libraries.
//!
//! What the reader may not see is taken out of the candidates before anything is counted, shared,
//! budgeted or read, so no part of an answer depends on it.

mod check;
mod definitions;
mod pool;
mod read;
mod search;
mod tree;

use std::fmt;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use anyhow::{Result, ensure};
use find_index::Index;

pub use definitions::SymbolDefinitions;
pub use find_symbols::{Kind, Program, run_apart, serve as serve_definitions};
pub use read::{Contents, Scratch};

/// What is looked for.
#[derive(Debug, Clone, Default)]
pub struct Query {
    /// A literal or a regex; for definitions, a name.
    pub pattern: String,
    pub regex: bool,
    /// Upper and lower case are told apart.
    pub case: bool,
    /// Whole words; for definitions, the exact name instead of a prefix.
    pub word: bool,
    /// Globs over paths. One without `/` matches the file name anywhere.
    pub include: Vec<String>,
    pub exclude: Vec<String>,
    /// Exact paths to look at; empty for all of them.
    pub paths: Vec<String>,
    /// Texts a file must all have, ignoring case.
    pub all: Vec<String>,
    /// Texts a file must have none of, ignoring case.
    pub none: Vec<String>,
    pub kind: Target,
    /// Change to search at; `None` is the tip.
    pub at: Option<u32>,
    /// Only paths after this one: the `next` of an earlier answer.
    pub after: Option<String>,
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub enum Target {
    #[default]
    Text,
    Definitions,
}

/// Caps of one answer. Values over the ceilings are lowered to them.
#[derive(Debug, Clone, Copy)]
pub struct Limits {
    /// Files with results.
    pub max_files: usize,
    /// Matching lines, or definitions.
    pub max_lines: usize,
    /// The same, within one file.
    pub per_file: usize,
    /// Lines shown around each match.
    pub context: u32,
    /// Size of the answer written as JSON, roughly.
    pub max_bytes: usize,
    /// Bytes of the contents looked at.
    pub max_read_bytes: u64,
    /// A file with more matching lines than `per_file` says how many it has in all.
    pub totals: bool,
    pub deadline: Duration,
    pub threads: usize,
}

impl Default for Limits {
    fn default() -> Self {
        Limits {
            max_files: 50,
            max_lines: 200,
            per_file: 20,
            context: 0,
            max_bytes: 1 << 20,
            max_read_bytes: 512 << 20,
            totals: false,
            deadline: Duration::from_secs(3),
            threads: 2,
        }
    }
}

impl Limits {
    fn clamped(mut self) -> Limits {
        self.max_files = self.max_files.clamp(1, 200);
        self.max_lines = self.max_lines.clamp(1, 1000);
        self.per_file = self.per_file.clamp(1, 500);
        self.context = self.context.min(5);
        self.max_bytes = self.max_bytes.min(1 << 20);
        self.deadline = self.deadline.min(Duration::from_secs(10));
        self.threads = self.threads.clamp(1, 16);
        self
    }
}

/// What the reader of an answer may not see; `None` sees everything.
pub struct Scope<'a> {
    pub hides: Option<&'a dyn Fn(&str) -> bool>,
}

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Answer {
    pub at: u32,
    /// By the bytes of the path.
    pub files: Vec<File>,
    /// Why this is not the whole answer.
    pub cut: Option<Cut>,
    /// `after` for the rest.
    pub next: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct File {
    pub path: String,
    /// The last change of the file at `at`; `None` without an index of this history.
    pub tx: Option<u32>,
    /// Empty for definitions.
    pub lines: Vec<Line>,
    /// Empty for text.
    pub defs: Vec<Def>,
    /// The file has more than what is here.
    pub more: bool,
    /// Of a text with `more`, if `Limits::totals` asked for it.
    pub total: Option<Total>,
}

/// All the matching lines of a file and the matches in them, each line counted up to 1,000.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Total {
    pub lines: u32,
    pub matches: u64,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Line {
    pub n: u32,
    pub text: String,
    /// Byte ranges of the matches within `text`; none in a line of context.
    pub spans: Vec<(u32, u32)>,
    /// Matches in the whole line, counted up to 1,000; zero in a line of context.
    pub matches: u32,
    /// `text` is a part of the line.
    pub clipped: bool,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Def {
    pub name: String,
    pub kind: Kind,
    pub start: u32,
    pub end: u32,
    pub text: String,
    /// `text` stops before `end`.
    pub clipped: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Cut {
    Files,
    Lines,
    Bytes,
    Read,
    Time,
}

/// Why there is no answer. None of them names a path, a content or what was looked for.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Error {
    Pattern,
    Glob,
    At,
    Source,
    Index,
    /// The process that takes out the definitions cannot be started.
    Definitions,
    /// The index has to be thrown away and built again.
    Damaged,
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(match self {
            Error::Pattern => "the pattern is not valid",
            Error::Glob => "a path glob is not valid",
            Error::At => "there is no such change",
            Error::Source => "the project could not be read",
            Error::Index => "the index could not be read",
            Error::Definitions => "the definitions could not be taken out",
            Error::Damaged => "the index is damaged",
        })
    }
}

impl std::error::Error for Error {}

fn index_error(e: anyhow::Error) -> Error {
    if e.is::<find_index::Damaged>() { Error::Damaged } else { Error::Index }
}

pub struct Engine<S> {
    /// `None`: every file is read.
    index: Option<Index>,
    /// The index is of another history: it only answers for contents, not for paths or changes.
    foreign: bool,
    source: S,
    /// The files at the tip and at one other change.
    trees: Mutex<Vec<Arc<tree::Tree>>>,
}

impl<S: Contents> Engine<S> {
    pub fn new(index: Index, source: S) -> Result<Engine<S>> {
        ensure!(index.tip() <= source.tip(), Error::Index);
        Ok(Self::with(Some(index), false, source))
    }

    /// Without an index: the same answers, reading every file, but for `File::tx`.
    pub fn direct(source: S) -> Engine<S> {
        Self::with(None, false, source)
    }

    /// With the index of another history, such as another trunk of the same project: it rules out the contents
    /// it knows, the files are those of `source`, and `File::tx` is not told.
    pub fn foreign(index: Index, source: S) -> Engine<S> {
        Self::with(Some(index), true, source)
    }

    fn with(index: Option<Index>, foreign: bool, source: S) -> Engine<S> {
        Engine {
            index,
            foreign,
            source,
            trees: Mutex::default(),
        }
    }

    /// Lays out the files of the tip now rather than in the first query.
    pub fn warm(&self) -> Result<()> {
        self.tree(self.source.tip()).map(|_| ())
    }

    /// Gives back the memory of the laid out trees.
    pub fn release(&self) {
        self.trees.lock().unwrap_or_else(|e| e.into_inner()).clear();
    }

    fn tree(&self, at: u32) -> Result<Arc<tree::Tree>> {
        let mut trees = self.trees.lock().unwrap_or_else(|e| e.into_inner());
        if let Some(tree) = trees.iter().find(|t| t.at == at) {
            return Ok(tree.clone());
        }
        let tip = self.source.tip();
        trees.retain(|t| (t.at == tip) != (at == tip));
        while trees.len() > 1 {
            trees.remove(0);
        }
        let tree = Arc::new(tree::Tree::build(&self.source, self.index.as_ref(), self.foreign, at)?);
        trees.push(tree.clone());
        Ok(tree)
    }
}
