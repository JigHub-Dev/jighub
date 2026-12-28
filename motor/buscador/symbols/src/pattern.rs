//! The `.scm` queries compiled to a table by node kind, to be matched during a single walk of the tree:
//! tree-sitter's query engine costs about as much as parsing. Only what our queries use is understood,
//! and anything else panics when the table is built.

use tree_sitter::{Language, Node, TreeCursor};

use crate::Kind;

enum Test {
    Kinds(Vec<u16>),
    /// `(_)`
    Named,
    /// `[…]`
    Alt(Vec<Pat>),
}

#[derive(Clone, Copy)]
enum Capture {
    Name,
    Arg,
    End,
    Keyword,
    Def(Kind),
}

struct Pat {
    test: Test,
    field: Option<u16>,
    /// A `.` before it: no named sibling may be skipped to reach it.
    anchored: bool,
    captures: Vec<Capture>,
    children: Vec<Pat>,
    /// A `.` after the last child.
    closed: bool,
}

struct Pattern {
    root: Pat,
    /// `(#eq? @keyword "…")`
    keyword: Option<String>,
}

pub(crate) struct Table {
    /// Later ones win over earlier ones.
    patterns: Vec<Pattern>,
    /// For each node kind, the patterns whose root may be one.
    by_kind: Vec<Vec<usize>>,
}

/// What a match captured.
#[derive(Clone, Default)]
pub(crate) struct Found<'t> {
    pub name: Option<Node<'t>>,
    pub arg: Option<Node<'t>>,
    pub end: Option<Node<'t>>,
    keyword: Option<Node<'t>>,
    pub def: Option<(Node<'t>, Kind)>,
    /// From the root of the match down to the parent of `def`.
    pub above: Vec<Node<'t>>,
}

/// The nodes from the root of a match to the one being looked at.
struct Link<'a, 't> {
    node: Node<'t>,
    up: Option<&'a Link<'a, 't>>,
}

/// Buffers for matching, and the work it may still do.
pub(crate) struct Matcher<'t> {
    cursor: TreeCursor<'t>,
    /// The children (and their field) of the nodes being matched, one stretch after another.
    kids: Vec<(Node<'t>, Option<u16>)>,
    pub work: u64,
}

type Then<'f, 't> = dyn FnMut(&mut Matcher<'t>, &mut Found<'t>) + 'f;

impl<'t> Matcher<'t> {
    pub fn new(root: Node<'t>, work: u64) -> Self {
        Matcher { cursor: root.walk(), kids: Vec::new(), work }
    }

    fn node(&mut self, p: &Pat, node: Node<'t>, field: Option<u16>, up: Option<&Link<'_, 't>>, found: &mut Found<'t>, then: &mut Then<'_, 't>) {
        if p.field.is_some() && p.field != field {
            return;
        }
        match &p.test {
            Test::Kinds(kinds) if !kinds.contains(&node.kind_id()) => return,
            Test::Named if !node.is_named() => return,
            _ => {}
        }
        let before = (!p.captures.is_empty()).then(|| found.clone());
        for &c in &p.captures {
            match c {
                Capture::Name => found.name = Some(node),
                Capture::Arg => found.arg = Some(node),
                Capture::End => found.end = Some(node),
                Capture::Keyword => found.keyword = Some(node),
                Capture::Def(kind) => {
                    found.def = Some((node, kind));
                    found.above.clear();
                    let mut link = up;
                    while let Some(l) = link {
                        found.above.push(l.node);
                        link = l.up;
                    }
                    found.above.reverse();
                }
            }
        }
        if let Test::Alt(alts) = &p.test {
            for alt in alts {
                self.node(alt, node, field, up, found, then);
            }
        } else if p.children.is_empty() {
            then(self, found);
        } else {
            let from = self.kids.len();
            self.cursor.reset(node);
            if self.cursor.goto_first_child() {
                loop {
                    self.kids.push((self.cursor.node(), self.cursor.field_id().map(|f| f.get())));
                    if !self.cursor.goto_next_sibling() {
                        break;
                    }
                }
            }
            let end = self.kids.len();
            self.work = self.work.saturating_sub((end - from) as u64);
            self.sequence(p, 0, from..end, &Link { node, up }, found, then);
            self.kids.truncate(from);
        }
        if let Some(before) = before {
            *found = before;
        }
    }

    /// Matches `parent.children[i..]`, in order, against the children in `kids`.
    fn sequence(&mut self, parent: &Pat, i: usize, kids: std::ops::Range<usize>, up: &Link<'_, 't>, found: &mut Found<'t>, then: &mut Then<'_, 't>) {
        let Some(p) = parent.children.get(i) else {
            return then(self, found);
        };
        let last = i + 1 == parent.children.len();
        for k in kids.clone() {
            let (node, field) = self.kids[k];
            self.work = self.work.saturating_sub(1);
            if self.work == 0 {
                return;
            }
            let closed = last && parent.closed && self.kids[k + 1..kids.end].iter().any(|(n, _)| n.is_named());
            if !closed {
                self.node(p, node, field, Some(up), found, &mut |m, found| {
                    m.sequence(parent, i + 1, k + 1..kids.end, up, found, then)
                });
            }
            if p.anchored && node.is_named() {
                break;
            }
        }
    }
}

impl Table {
    /// The patterns that capture a `@definition.*`; those with `@doc` are replaced by ours.
    pub fn new(language: &Language, sources: &[&str]) -> Table {
        let source = sources.join("\n");
        let tokens = tokens(&source);
        let mut patterns = Vec::new();
        let mut at = 0;
        while at < tokens.len() {
            let start = at;
            at = after_pattern(&tokens, at);
            let text = &tokens[start..at];
            let defines = text.iter().any(|t| t.starts_with("@definition."));
            if defines && !text.contains(&"@doc") {
                let mut c = Compiler { language, tokens: text, at: 0, keyword: None };
                let root = c.pattern();
                assert_eq!(c.at, text.len(), "not understood: {text:?}");
                patterns.push(Pattern { root, keyword: c.keyword });
            }
        }
        let mut by_kind = vec![Vec::new(); language.node_kind_count()];
        for (i, p) in patterns.iter().enumerate() {
            let mut roots = Vec::new();
            root_kinds(&p.root, &mut roots);
            roots.sort_unstable();
            roots.dedup();
            for id in roots {
                by_kind[usize::from(id)].push(i);
            }
        }
        Table { patterns, by_kind }
    }

    /// The patterns that may match at a node of this kind.
    pub fn at(&self, kind: u16) -> &[usize] {
        self.by_kind.get(usize::from(kind)).map_or(&[], Vec::as_slice)
    }

    /// Every match of pattern `i` rooted at `node`.
    pub fn matches<'t>(&self, i: usize, m: &mut Matcher<'t>, node: Node<'t>, content: &[u8], hit: &mut dyn FnMut(&Found<'t>)) {
        let p = &self.patterns[i];
        m.node(&p.root, node, None, None, &mut Found::default(), &mut |_, found| {
            let kept = p.keyword.as_ref().is_none_or(|word| {
                found.keyword.is_some_and(|k| &content[k.byte_range()] == word.as_bytes())
            });
            if kept {
                hit(found);
            }
        });
    }
}

fn root_kinds(p: &Pat, out: &mut Vec<u16>) {
    match &p.test {
        Test::Kinds(kinds) => out.extend(kinds),
        Test::Alt(alts) => alts.iter().for_each(|a| root_kinds(a, out)),
        Test::Named => panic!("a pattern cannot start at any node"),
    }
}

fn tokens(source: &str) -> Vec<&str> {
    let mut out = Vec::new();
    let mut rest = source;
    while let Some(c) = rest.chars().next() {
        let len = match c {
            ';' => {
                rest = rest.split_once('\n').map_or("", |(_, r)| r);
                continue;
            }
            '"' => {
                let mut escaped = false;
                let end = rest.bytes().skip(1).position(|b| {
                    let end = b == b'"' && !escaped;
                    escaped = b == b'\\' && !escaped;
                    end
                });
                end.expect("unclosed string") + 2
            }
            '(' | ')' | '[' | ']' | '.' | '!' | '*' | '+' | '?' | ':' => 1,
            c if c.is_whitespace() => {
                rest = &rest[c.len_utf8()..];
                continue;
            }
            // Captures and predicates keep their dots and marks.
            '@' => rest.find(|c: char| !(c.is_alphanumeric() || "@_.-".contains(c))).unwrap_or(rest.len()),
            '#' => rest.find(|c: char| c.is_whitespace() || c == ')').unwrap_or(rest.len()),
            _ => rest.find(|c: char| !(c.is_alphanumeric() || "_-".contains(c))).unwrap_or(rest.len()).max(1),
        };
        out.push(&rest[..len]);
        rest = &rest[len..];
    }
    out
}

/// Where the top-level pattern starting at `at` ends, captures included.
fn after_pattern(tokens: &[&str], mut at: usize) -> usize {
    let mut depth = 0;
    loop {
        match tokens[at] {
            "(" | "[" => depth += 1,
            ")" | "]" => depth -= 1,
            _ => {}
        }
        at += 1;
        if depth == 0 {
            break;
        }
    }
    while tokens.get(at).is_some_and(|t| t.starts_with('@') || ["*", "+", "?"].contains(t)) {
        at += 1;
    }
    at
}

struct Compiler<'a> {
    language: &'a Language,
    tokens: &'a [&'a str],
    at: usize,
    keyword: Option<String>,
}

impl<'a> Compiler<'a> {
    fn peek(&self) -> &'a str {
        self.tokens.get(self.at).copied().unwrap_or("")
    }

    fn next(&mut self) -> &'a str {
        let t = self.peek();
        self.at += 1;
        t
    }

    fn kinds(&self, name: &str, named: bool) -> Vec<u16> {
        let l = self.language;
        let ids: Vec<u16> = (0..l.node_kind_count() as u16)
            .filter(|&id| l.node_kind_for_id(id) == Some(name) && l.node_kind_is_named(id) == named && l.node_kind_is_visible(id))
            .collect();
        assert!(!ids.is_empty(), "no node kind {name:?}");
        ids
    }

    fn pattern(&mut self) -> Pat {
        let mut p = Pat { test: Test::Named, field: None, anchored: false, captures: Vec::new(), children: Vec::new(), closed: false };
        match self.next() {
            "[" => {
                let mut alts = Vec::new();
                while self.peek() != "]" {
                    alts.push(self.pattern());
                }
                self.next();
                p.test = Test::Alt(alts);
            }
            // A group: one pattern and its predicates.
            "(" if matches!(self.peek(), "(" | "[") => {
                p = self.pattern();
                while self.peek() == "(" {
                    self.next();
                    assert_eq!((self.next(), self.next()), ("#eq?", "@keyword"), "predicate not understood");
                    self.keyword = Some(self.next().trim_matches('"').to_string());
                    assert_eq!(self.next(), ")");
                }
                assert_eq!(self.next(), ")");
            }
            "(" => {
                let name = self.next();
                if name != "_" {
                    p.test = Test::Kinds(self.kinds(name, true));
                }
                let mut anchored = false;
                loop {
                    match self.peek() {
                        ")" => break,
                        "." => {
                            self.next();
                            anchored = true;
                            continue;
                        }
                        _ => {}
                    }
                    let field = (self.tokens.get(self.at + 1) == Some(&":")).then(|| {
                        let name = self.next();
                        self.next();
                        self.language.field_id_for_name(name).unwrap_or_else(|| panic!("no field {name:?}")).get()
                    });
                    let mut child = self.pattern();
                    child.field = field;
                    child.anchored = std::mem::take(&mut anchored);
                    p.children.push(child);
                }
                p.closed = anchored;
                self.next();
            }
            t if t.starts_with('"') => p.test = Test::Kinds(self.kinds(t.trim_matches('"'), false)),
            t => panic!("not understood: {t:?}"),
        }
        while self.peek().starts_with('@') {
            let capture = match &self.next()[1..] {
                "name" => Capture::Name,
                "arg" => Capture::Arg,
                "end" => Capture::End,
                "keyword" => Capture::Keyword,
                other => match other.strip_prefix("definition.").map(kind_of) {
                    Some(kind) => Capture::Def(kind),
                    // Upstream also captures things we do not use.
                    None => continue,
                },
            };
            p.captures.push(capture);
        }
        p
    }
}

fn kind_of(capture: &str) -> Kind {
    match capture {
        "function" => Kind::Function,
        "method" => Kind::Method,
        "struct" => Kind::Struct,
        "class" => Kind::Class,
        "enum" => Kind::Enum,
        "trait" => Kind::Trait,
        "interface" => Kind::Interface,
        "type" => Kind::Type,
        "constant" => Kind::Const,
        "variable" => Kind::Var,
        "macro" => Kind::Macro,
        "module" => Kind::Module,
        "field" | "property" => Kind::Field,
        other => panic!("unknown kind of definition {other:?}"),
    }
}
