//! Annotation macros that break tree-sitter's C and C++ parse are blanked out
//! before parsing. Offsets and line numbers stay the same.

use std::borrow::Cow;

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
    let mut i = 0;
    while i < content.len() {
        if !is_word(content[i]) {
            i += 1;
            continue;
        }
        let start = i;
        while i < content.len() && is_word(content[i]) {
            i += 1;
        }
        let word = &content[start..i];
        let annotation = word.starts_with(b"__") && ANNOTATIONS.contains(&word);
        if annotation || is_export_macro(word, &content[..start]) {
            // Not where the macro itself is being defined.
            let before = content[..start].trim_ascii_end();
            if !before.ends_with(b"define") && !before.ends_with(b"ifdef") {
                out.to_mut()[start..i].fill(b' ');
            }
        }
    }
    out
}
