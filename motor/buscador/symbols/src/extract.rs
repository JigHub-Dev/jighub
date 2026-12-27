use std::collections::HashMap;
use std::ops::{ControlFlow, Range};
use std::time::Instant;

use tree_sitter::{Node, Query, QueryCursor, QueryCursorOptions, StreamingIterator, Tree};

use crate::{Def, Kind};

const MAX_NAME: usize = 512;
const MAX_CHILDREN: usize = 100_000;

/// The query is quadratic in the children of one node, and does not check the
/// clock meanwhile. Only a long node can have that many, so this is cheap.
fn too_wide(root: Node) -> bool {
    let mut long = vec![root];
    while let Some(node) = long.pop() {
        if node.child_count() as usize > MAX_CHILDREN {
            return true;
        }
        let mut cursor = node.walk();
        long.extend(node.children(&mut cursor).filter(|c| c.byte_range().len() > MAX_CHILDREN));
    }
    false
}

/// A `@definition.*` / `@name` pair from the query.
struct Hit<'t> {
    pattern: usize,
    kind: Kind,
    name: Node<'t>,
    node_id: usize,
    /// Start byte of that node.
    start: usize,
    /// Where the definition ends, when it spills into the next node.
    end: Option<Node<'t>>,
}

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

pub(crate) fn defs(
    tree: &Tree,
    query: &Query,
    doc_kinds: &[bool],
    content: &[u8],
    deadline: Instant,
) -> (Vec<Def>, bool) {
    if too_wide(tree.root_node()) {
        return (Vec::new(), true);
    }
    let (hits, timed_out) = matches(tree, query, content, deadline);
    let (mut raws, comments) = walk(tree, hits, doc_kinds, content);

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
    (finish(raws), timed_out)
}

fn kind_of(capture: &str) -> Option<Kind> {
    Some(match capture.strip_prefix("definition.")? {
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
        _ => return None,
    })
}

/// Runs the query. One hit per name; the latest pattern wins.
fn matches<'t>(
    tree: &'t Tree,
    query: &Query,
    content: &[u8],
    deadline: Instant,
) -> (HashMap<usize, Hit<'t>>, bool) {
    let mut hits: HashMap<usize, Hit> = HashMap::new();
    let names = query.capture_names();
    let mut timed_out = false;
    let mut expired = |_: &tree_sitter::QueryCursorState| {
        if Instant::now() >= deadline {
            timed_out = true;
            ControlFlow::Break(())
        } else {
            ControlFlow::Continue(())
        }
    };
    let mut cursor = QueryCursor::new();
    cursor.set_match_limit(1024);
    let options = QueryCursorOptions::new().progress_callback(&mut expired);
    let mut it = cursor.matches_with_options(query, tree.root_node(), content, options);
    while let Some(m) = it.next() {
        let (mut name, mut def, mut arg, mut end) = (None, None, None, None);
        for c in m.captures() {
            let capture = names[c.index as usize];
            if capture == "name" {
                name = Some(c.node);
            } else if capture == "arg" {
                arg = Some(c.node);
            } else if capture == "end" {
                end = Some(c.node);
            } else if let Some(kind) = kind_of(capture) {
                def = Some((c.node, kind));
            }
        }
        let (Some(mut name), Some((node, mut kind))) = (name, def) else {
            continue;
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
        if let Some(arg) = arg
            && content[name.byte_range()].starts_with(b"SYSCALL_DEFINE")
        {
            name = arg;
        }
        let hit = Hit { pattern: m.pattern_index, kind, name, node_id: node.id(), start: node.start_byte(), end };
        match hits.get(&name.start_byte()) {
            Some(old) if old.pattern > hit.pattern => {}
            _ => {
                hits.insert(name.start_byte(), hit);
            }
        }
    }
    drop(it);
    (hits, timed_out)
}

/// One pass over the tree: resolves each hit with its ancestors at hand (asking
/// a node for its parent is slow) and notes the comment lines.
fn walk(
    tree: &Tree,
    hits: HashMap<usize, Hit>,
    doc_kinds: &[bool],
    content: &[u8],
) -> (Vec<Raw>, HashMap<usize, usize>) {
    // Sorted by where the node starts, to be met in the same order as the walk.
    let mut pending: Vec<Hit> = hits.into_values().collect();
    pending.sort_by_key(|h| (h.start, h.node_id));
    let mut next = 0;
    let mut raws = Vec::new();
    // Last row of a comment or attribute -> its first row.
    let mut comments = HashMap::new();
    let mut stack: Vec<Node> = Vec::new();
    let mut cursor = tree.walk();
    loop {
        let node = cursor.node();
        if doc_kinds.get(node.kind_id() as usize) == Some(&true) && is_doc(node, content) {
            comments.entry(end_row(node)).or_insert(node.start_position().row);
        }
        let start = node.start_byte();
        while pending.get(next).is_some_and(|h| h.start < start) {
            next += 1;
        }
        // Several hits may share a node, and several nodes a start byte.
        for hit in pending[next..].iter().take_while(|h| h.start == start) {
            if hit.node_id == node.id() {
                raws.extend(resolve(hit, node, &stack, content));
            }
        }
        if cursor.goto_first_child() {
            stack.push(node);
            continue;
        }
        while !cursor.goto_next_sibling() {
            if !cursor.goto_parent() {
                return (raws, comments);
            }
            stack.pop();
        }
    }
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

fn resolve(hit: &Hit, node: Node, stack: &[Node], content: &[u8]) -> Option<Raw> {
    let mut kind = hit.kind;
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

    let range = hit.name.byte_range();
    let name = &content[range.clone()];
    if name.is_empty() || name.len() > MAX_NAME {
        return None;
    }
    Some(Raw {
        name: String::from_utf8_lossy(name).into_owned(),
        kind,
        name_bytes: range.start as u32..range.end as u32,
        name_line: hit.name.start_position().row as u32 + 1,
        start_row: outer.start_position().row,
        end_row: end_row(hit.end.unwrap_or(outer)),
        start_byte: outer.start_byte(),
        end_byte: hit.end.unwrap_or(outer).end_byte(),
    })
}

/// Sorts outer before inner and links each definition to its parent.
fn finish(mut raws: Vec<Raw>) -> Vec<Def> {
    raws.sort_by(|a, b| {
        (a.start_row, a.start_byte, b.end_byte, a.name_line, &a.name).cmp(&(
            b.start_row,
            b.start_byte,
            a.end_byte,
            b.name_line,
            &b.name,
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
