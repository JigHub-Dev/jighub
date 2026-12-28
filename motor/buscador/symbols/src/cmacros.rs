//! Annotation macros that break tree-sitter's C and C++ parse are blanked out
//! before parsing. Offsets and line numbers stay the same.

use std::borrow::Cow;

use memchr::memmem;

const ANNOTATIONS: &[&[u8]] = &[
    b"__init",
    b"__exit",
    b"__initdata",
    b"__initconst",
    b"__ro_after_init",
    b"__must_check",
    b"__maybe_unused",
    b"__always_unused",
    b"__always_inline",
    b"__cold",
    b"__weak",
    b"__sched",
    b"__cpuidle",
    b"__user",
    b"__kernel",
    b"__iomem",
    b"__percpu",
    b"__rcu",
    b"__force",
    b"__net_init",
    b"__net_exit",
    b"__latent_entropy",
    b"__printf_like",
    b"__ref",
];

fn is_word(b: u8) -> bool {
    b.is_ascii_alphanumeric() || b == b'_'
}

/// `FOO_API` or `FOO_EXPORT` right after `class` or `struct`.
fn is_export_macro(word: &[u8], before: &[u8]) -> bool {
    let before = before.trim_ascii_end();
    (before.ends_with(b"class") || before.ends_with(b"struct"))
        && (word.ends_with(b"_API") || word.ends_with(b"_EXPORT"))
        && word.iter().all(|&b| !b.is_ascii_lowercase())
}

pub(crate) fn blank(content: &[u8]) -> Cow<'_, [u8]> {
    let mut out = Cow::Borrowed(content);
    let mut wipe = |start: usize, end: usize| {
        // Not where the macro itself is being defined.
        let before = content[..start].trim_ascii_end();
        if !before.ends_with(b"define") && !before.ends_with(b"ifdef") {
            out.to_mut()[start..end].fill(b' ');
        }
    };
    let word_end = |from: usize| from + content[from..].iter().take_while(|&&b| is_word(b)).count();
    let starts_word = |at: usize| at == 0 || !is_word(content[at - 1]);
    for start in memmem::find_iter(content, b"__").filter(|&at| starts_word(at)) {
        let end = word_end(start);
        if ANNOTATIONS.contains(&&content[start..end]) {
            wipe(start, end);
        }
    }
    for suffix in [&b"_API"[..], b"_EXPORT"] {
        for at in memmem::find_iter(content, suffix) {
            let end = at + suffix.len();
            if content.get(end).is_some_and(|&b| is_word(b)) {
                continue;
            }
            let start = at - content[..at].iter().rev().take_while(|&&b| is_word(b)).count();
            if is_export_macro(&content[start..end], &content[..start]) {
                wipe(start, end);
            }
        }
    }
    out
}
