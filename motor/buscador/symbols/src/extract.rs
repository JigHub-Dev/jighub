use std::collections::HashMap;
use std::ops::Range;

use tree_sitter::{Node, Tree};

use crate::pattern::{Found, Matcher, Table};
use crate::{Def, Kind};

const MAX_NAME: usize = 512;
/// Nodes the walk may look at, per byte of content: an ordinary file needs a few, and only a shape
/// that would blow up the matching needs more.
const WALK_STEPS_PER_BYTE: u64 = 32;

/// A definition with its context resolved, before comments and parents.
struct Raw {
    name: String,
    kind: Kind,
    name_bytes: Range<u32>,
    name_line: u32,
    start_row: usize,
    end_row: usize,
    start_byte: usize,
    end_byte: usize,
}

/// The definitions of a tree, and whether the walk had to stop short. One pass: matches the patterns
/// at each node, resolves each with its ancestors at hand (asking a node for its parent is slow) and
/// notes the comment lines.
pub(crate) fn defs(tree: &Tree, table: &Table, doc_kinds: &[bool], content: &[u8]) -> (Vec<Def>, bool) {
    let mut matcher = Matcher::new(tree.root_node(), WALK_STEPS_PER_BYTE * content.len() as u64 + 10_000);
    // Name start -> pattern and definition: one per name, the latest pattern wins.
    let mut hits: HashMap<usize, (usize, Option<Raw>)> = HashMap::new();
    // Last row of a comment or attribute -> its first row.
    let mut comments = HashMap::new();
    let mut stack: Vec<Node> = Vec::new();
    let mut cursor = tree.walk();
    let cut = 'walk: loop {
        let node = cursor.node();
        if doc_kinds.get(node.kind_id() as usize) == Some(&true) && is_doc(node, content) {
            comments.entry(end_row(node)).or_insert(node.start_position().row);
        }
        // Resolving a match climbs its ancestors: deeply nested ones would make that quadratic.
        let mut climbed = 1;
        for &pattern in table.at(node.kind_id()) {
            table.matches(pattern, &mut matcher, node, content, &mut |found| {
                climbed += stack.len() as u64;
                record(pattern, found, &mut stack, content, &mut hits);
            });
        }
        matcher.work = matcher.work.saturating_sub(climbed);
        if matcher.work == 0 {
            break true;
        }
        if cursor.goto_first_child() {
            stack.push(node);
            continue;
        }
        while !cursor.goto_next_sibling() {
            if !cursor.goto_parent() {
                break 'walk false;
            }
            stack.pop();
        }
    };
    let mut raws: Vec<Raw> = hits.into_values().filter_map(|(_, raw)| raw).collect();

    // Extend each definition over the comments and attributes stuck above it.
    for r in &mut raws {
        let mut row = r.start_row;
        loop {
            // One that ends on this row (multi-line attribute) or just above.
            let above = [Some(row), row.checked_sub(1)]
                .into_iter()
                .flatten()
                .filter_map(|end| comments.get(&end))
                .find(|&&first| first < row);
            match above {
                Some(&first) => row = first,
                None => break,
            }
        }
        r.start_row = row;
    }
    (finish(raws), cut)
}

/// Keeps what a match defines, unless a later pattern already named it. `stack` holds the
/// ancestors of the root of the match.
fn record<'t>(
    pattern: usize,
    found: &Found<'t>,
    stack: &mut Vec<Node<'t>>,
    content: &[u8],
    hits: &mut HashMap<usize, (usize, Option<Raw>)>,
) {
    let (Some(mut name), Some((node, mut kind))) = (found.name, found.def) else {
        return;
    };
    // `a::b::c` and `f<T>` are named by their last part.
    while matches!(name.kind(), "qualified_identifier" | "template_function") {
        if name.kind() == "qualified_identifier" && kind == Kind::Function {
            kind = Kind::Method;
        }
        match name.child_by_field_name("name") {
            Some(inner) => name = inner,
            None => break,
        }
    }
    // `SYSCALL_DEFINE3(read, …)` defines `read`, not the macro.
    if let Some(arg) = found.arg
        && content[name.byte_range()].starts_with(b"SYSCALL_DEFINE")
    {
        name = arg;
    }
    if hits.get(&name.start_byte()).is_some_and(|&(old, _)| old > pattern) {
        return;
    }
    let below = stack.len();
    stack.extend_from_slice(&found.above);
    let raw = resolve(kind, name, found.end, node, stack, content);
    stack.truncate(below);
    hits.insert(name.start_byte(), (pattern, raw));
}

/// Whether a comment, attribute or decorator is alone at the start of its line.
fn is_doc(node: Node, content: &[u8]) -> bool {
    let start = node.start_byte();
    let text = &content[start..];
    // Inner docs belong to what is around them, and a shebang to the file.
    if text.starts_with(b"//!") || text.starts_with(b"/*!") || (start == 0 && text.starts_with(b"#!"))
    {
        return false;
    }
    content[..start]
        .iter()
        .rev()
        .take_while(|&&b| b != b'\n')
        .all(|b| b.is_ascii_whitespace())
}

/// The last row a node really touches: some include the final newline.
fn end_row(node: Node) -> usize {
    let (start, end) = (node.start_position(), node.end_position());
    if end.column == 0 && end.row > start.row { end.row - 1 } else { end.row }
}

fn resolve(
    mut kind: Kind,
    name_node: Node,
    end: Option<Node>,
    node: Node,
    stack: &[Node],
    content: &[u8],
) -> Option<Raw> {
    let mut outer = node;
    // `depth` ancestors remain above `outer`.
    let mut depth = stack.len();

    match node.kind() {
        // C and C++: only a declarator that has a body is a definition.
        "function_declarator" if matches!(kind, Kind::Function | Kind::Method) => loop {
            depth = depth.checked_sub(1)?;
            outer = stack[depth];
            match outer.kind() {
                "function_definition" => break,
                "pointer_declarator" | "reference_declarator" | "parenthesized_declarator"
                | "function_declarator" | "attributed_declarator" | "ERROR" => {}
                _ => return None,
            }
        },
        "struct_specifier" | "union_specifier" | "enum_specifier" | "class_specifier" => {
            node.child_by_field_name("body")?;
        }
        _ => {}
    }

    // Widen over wrappers that hold only this definition.
    while depth > 0 {
        let parent = stack[depth - 1];
        let wraps = match parent.kind() {
            "decorated_definition" | "export_statement" | "template_declaration"
            | "ambient_declaration" => true,
            "lexical_declaration" | "variable_declaration" | "type_declaration"
            | "const_declaration" | "var_declaration" | "expression_statement" => {
                parent.named_child_count() == 1
            }
            _ => false,
        };
        if !wraps {
            break;
        }
        outer = parent;
        depth -= 1;
    }

    if kind == Kind::Function {
        // The nearest enclosing type or function says whether it is a method.
        let owner = stack[..depth].iter().rev().find_map(|a| match a.kind() {
            "impl_item" | "trait_item" | "class_definition" | "class_specifier"
            | "struct_specifier" | "struct_declaration" | "union_declaration"
            | "enum_declaration" => Some(true),
            "function_item" | "function_definition" | "function_declaration" => Some(false),
            _ => None,
        });
        if owner == Some(true) {
            kind = Kind::Method;
        }
    }

    let range = name_node.byte_range();
    let name = &content[range.clone()];
    // What starts with a digit comes from a broken parse, except a numeric key (`number`, JavaScript)
    // or a shell function (`word`).
    let numbered = name.first().is_some_and(u8::is_ascii_digit) && !matches!(name_node.kind(), "number" | "word");
    if name.is_empty() || numbered || name.len() > MAX_NAME {
        return None;
    }
    Some(Raw {
        name: String::from_utf8_lossy(name).into_owned(),
        kind,
        name_bytes: range.start as u32..range.end as u32,
        name_line: name_node.start_position().row as u32 + 1,
        start_row: outer.start_position().row,
        end_row: end_row(end.unwrap_or(outer)),
        start_byte: outer.start_byte(),
        end_byte: end.unwrap_or(outer).end_byte(),
    })
}

/// Sorts outer before inner and links each definition to its parent.
fn finish(mut raws: Vec<Raw>) -> Vec<Def> {
    raws.sort_by(|a, b| {
        (a.start_row, a.start_byte, b.end_byte, a.name_line, &a.name, a.name_bytes.start).cmp(&(
            b.start_row,
            b.start_byte,
            a.end_byte,
            b.name_line,
            &b.name,
            b.name_bytes.start,
        ))
    });
    // Indexes of the definitions still open.
    let mut open: Vec<usize> = Vec::new();
    let mut defs = Vec::with_capacity(raws.len());
    for (i, r) in raws.iter().enumerate() {
        while let Some(&top) = open.last() {
            let t = &raws[top];
            let same = t.start_byte == r.start_byte && t.end_byte == r.end_byte;
            if !same && t.start_byte <= r.start_byte && r.end_byte <= t.end_byte {
                break;
            }
            open.pop();
        }
        defs.push(Def {
            name: r.name.clone(),
            kind: r.kind,
            name_bytes: r.name_bytes.clone(),
            name_line: r.name_line,
            start_line: r.start_row as u32 + 1,
            end_line: r.end_row as u32 + 1,
            parent: open.last().map(|&p| p as u32),
        });
        open.push(i);
    }
    defs
}
