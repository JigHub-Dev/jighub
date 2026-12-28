//! Definitions, with tree-sitter.
//!
//! Lines are 1-based. A C/C++ prototype is not a definition and is not reported;
//! Rust, TypeScript, Go, Java and C# interface methods are.

mod apart;
mod cmacros;
mod extract;
mod lang;
mod pattern;

use std::cell::Cell;
use std::ops::{ControlFlow, Range};
use std::time::Duration;

use tree_sitter::{ParseOptions, Tree};

pub use apart::{Extractor, Program, run_apart, serve};
pub use lang::Lang;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    Function,
    Method,
    Struct,
    Class,
    Enum,
    Trait,
    Interface,
    Type,
    Const,
    Var,
    Macro,
    Module,
    Field,
}

/// All of them, in order.
const KINDS: [Kind; 13] = [
    Kind::Function,
    Kind::Method,
    Kind::Struct,
    Kind::Class,
    Kind::Enum,
    Kind::Trait,
    Kind::Interface,
    Kind::Type,
    Kind::Const,
    Kind::Var,
    Kind::Macro,
    Kind::Module,
    Kind::Field,
];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Def {
    pub name: String,
    pub kind: Kind,
    /// Where the name is in the content.
    pub name_bytes: Range<u32>,
    pub name_line: u32,
    /// First line, including the doc comments and attributes stuck above.
    pub start_line: u32,
    pub end_line: u32,
    /// Index, in the same list, of the smallest definition around this one.
    pub parent: Option<u32>,
}

/// How the last call went.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Status {
    #[default]
    Complete,
    /// Parsed with errors: the result is what could be recovered.
    SyntaxErrors,
    /// Over the size cap: nothing was parsed.
    TooLarge,
    /// Over a cap, of work or of time, or a shape that would blow it: partial or empty.
    Exhausted,
}

/// Caps on what one file may cost. The same file must give the same definitions on any machine, so the
/// one that counts is on work; the one on time is far from what any real code takes.
///
/// The parse spends work each time tree-sitter reports progress (every 100 parser operations,
/// whether or not it moved on in the file), several times as much while it is recovering from an
/// error, which is slower, and for each piece of the file it reads.
#[derive(Clone, Copy, Debug)]
pub struct Limits {
    pub max_bytes: usize,
    /// Allowed to any file, in progress reports of a parse that goes well.
    pub steps: u64,
    /// And that many more per KiB of it.
    pub steps_per_kib: u64,
    /// Processor time of the parse, allowed to any file.
    pub time: Duration,
    /// And that much more per KiB of it.
    pub time_per_kib: Duration,
}

impl Default for Limits {
    fn default() -> Self {
        // Real code takes at most a quarter of this time. Debug builds do not optimize the C code.
        let slower = if cfg!(debug_assertions) { 8 } else { 1 };
        Limits {
            max_bytes: 1 << 20,
            steps: 20_000,
            steps_per_kib: 100,
            time: Duration::from_millis(250) * slower,
            time_per_kib: Duration::from_millis(2) * slower,
        }
    }
}

impl Limits {
    /// The time a file this long may take.
    pub fn time_of(&self, len: usize) -> Duration {
        self.time + self.time_per_kib * (len >> 10) as u32
    }
}

/// The parser is handed the content in pieces this long, to count how much it reads.
const CHUNK: usize = 4096;
/// Steps that reading one piece is worth: one operation may lex the rest of the file, again and again.
const CHUNK_STEPS: u64 = 8;
/// Steps that a progress report is worth while recovering from an error.
const ERROR_STEPS: u64 = 8;

/// The processor time of this thread: unlike the clock, a busy machine does not add to it.
fn worked() -> Duration {
    let mut t = libc::timespec { tv_sec: 0, tv_nsec: 0 };
    // SAFETY: `t` is a valid `timespec` to write to.
    let read = unsafe { libc::clock_gettime(libc::CLOCK_THREAD_CPUTIME_ID, &mut t) };
    assert_eq!(read, 0, "every thread has a clock");
    Duration::new(t.tv_sec as u64, t.tv_nsec as u32)
}

/// Reusable parser; one per thread.
pub struct Parser {
    inner: tree_sitter::Parser,
    pub limits: Limits,
    status: Status,
}

impl Default for Parser {
    fn default() -> Self {
        Self::new()
    }
}

impl Parser {
    pub fn new() -> Self {
        Self::with_limits(Limits::default())
    }

    pub fn with_limits(limits: Limits) -> Self {
        Parser { inner: tree_sitter::Parser::new(), limits, status: Status::Complete }
    }

    pub fn status(&self) -> Status {
        self.status
    }

    /// The definitions in `content`, sorted by `start_line`.
    pub fn defs(&mut self, lang: Lang, content: &[u8]) -> Vec<Def> {
        let lang = lang.resolve(content);
        let source = match lang {
            Lang::C | Lang::Cpp => cmacros::blank(content),
            _ => content.into(),
        };
        let Some(tree) = self.parse(lang, &source) else {
            return Vec::new();
        };
        let (defs, cut) = extract::defs(&tree, lang.table(), lang.doc_kinds(), content);
        if cut {
            self.status = Status::Exhausted;
        }
        defs
    }

    fn parse(&mut self, lang: Lang, content: &[u8]) -> Option<Tree> {
        if content.len() > self.limits.max_bytes {
            self.status = Status::TooLarge;
            return None;
        }
        self.inner.set_language(&lang.grammar()).expect("grammar matches the runtime");
        let budget = self.limits.steps + self.limits.steps_per_kib * (content.len() as u64 >> 10);
        let end = worked() + self.limits.time_of(content.len());
        let (spent, over) = (Cell::new(0), Cell::new(false));
        let spend = |steps: u64| {
            spent.set(spent.get() + steps);
            over.set(over.get() || spent.get() > budget || worked() > end);
            over.get()
        };
        let mut progress = |state: &tree_sitter::ParseState| {
            if spend(if state.has_error() { ERROR_STEPS } else { 1 }) {
                ControlFlow::Break(())
            } else {
                ControlFlow::Continue(())
            }
        };
        let tree = self.inner.parse_with_options(
            &mut |i, _| {
                // Over the cap the file ends here: many reads may come before the next report.
                let rest = if spend(CHUNK_STEPS) { &[] } else { content.get(i..).unwrap_or_default() };
                &rest[..rest.len().min(CHUNK)]
            },
            None,
            Some(ParseOptions::new().progress_callback(&mut progress)),
        );
        // A tree of a file cut short is not of this file.
        let tree = tree.filter(|_| !over.get());
        self.status = match &tree {
            None => {
                // Otherwise the next parse would resume this one.
                self.inner.reset();
                Status::Exhausted
            }
            Some(t) if t.root_node().has_error() => Status::SyntaxErrors,
            Some(_) => Status::Complete,
        };
        tree
    }
}
