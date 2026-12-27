//! Definitions, with tree-sitter.
//!
//! Lines are 1-based. A C/C++ prototype is not a definition and is not reported;
//! Rust, TypeScript, Go, Java and C# interface methods are.

mod cmacros;
mod extract;
mod lang;

use std::ops::{ControlFlow, Range};
use std::time::{Duration, Instant};

use tree_sitter::{ParseOptions, Tree};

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
    /// Over the time cap, or a shape that would blow it: partial or empty.
    TimedOut,
}

#[derive(Clone, Copy, Debug)]
pub struct Limits {
    pub max_bytes: usize,
    /// Per file, for parsing and matching together.
    pub timeout: Duration,
}

impl Default for Limits {
    fn default() -> Self {
        Limits { max_bytes: 1 << 20, timeout: Duration::from_millis(200) }
    }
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
        // Compiled outside the time cap: it happens once per process.
        let query = lang.query();
        let deadline = Instant::now() + self.limits.timeout;
        let source = match lang {
            Lang::C | Lang::Cpp => cmacros::blank(content),
            _ => content.into(),
        };
        let Some(tree) = self.parse(lang, &source, deadline) else {
            return Vec::new();
        };
        let (defs, timed_out) =
            extract::defs(&tree, query, lang.doc_kinds(), content, deadline);
        if timed_out {
            self.status = Status::TimedOut;
        }
        defs
    }

    fn parse(&mut self, lang: Lang, content: &[u8], deadline: Instant) -> Option<Tree> {
        if content.len() > self.limits.max_bytes {
            self.status = Status::TooLarge;
            return None;
        }
        self.inner.set_language(&lang.grammar()).expect("grammar matches the runtime");
        let mut expired = |_: &tree_sitter::ParseState| {
            if Instant::now() >= deadline {
                ControlFlow::Break(())
            } else {
                ControlFlow::Continue(())
            }
        };
        let tree = self.inner.parse_with_options(
            &mut |i, _| content.get(i..).unwrap_or_default(),
            None,
            Some(ParseOptions::new().progress_callback(&mut expired)),
        );
        self.status = match &tree {
            None => {
                // Otherwise the next parse would resume this one.
                self.inner.reset();
                Status::TimedOut
            }
            Some(t) if t.root_node().has_error() => Status::SyntaxErrors,
            Some(_) => Status::Complete,
        };
        tree
    }
}
