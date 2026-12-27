//! One byte per character: the form of a text that grams are taken from.

use casefold::index_fold_char;

/// Byte written for every byte that is not part of valid UTF-8.
const INVALID: u8 = 0xFF;

/// The fold of one character. KELVIN SIGN and LONG S match ASCII letters when case is ignored,
/// so they fold to those letters.
#[inline]
pub(crate) fn fold_char(c: char) -> u8 {
    match c {
        '\u{212A}' => b'k',
        '\u{017F}' => b's',
        _ => index_fold_char(c),
    }
}

/// Replaces `out` with the fold of `content`. `\n` and NUL are kept.
pub fn fold(content: &[u8], out: &mut Vec<u8>) {
    out.clear();
    out.reserve(content.len());
    let mut rest = content;
    loop {
        let ascii = ascii_len(rest);
        out.extend(rest[..ascii].iter().map(u8::to_ascii_lowercase));
        rest = &rest[ascii..];
        if rest.is_empty() {
            return;
        }
        // Runs of non-ASCII text stay here, without going back to the ASCII scan.
        while let Some(&lead) = rest.first().filter(|b| !b.is_ascii()) {
            let len = match lead {
                0xC2..=0xDF => 2,
                0xE0..=0xEF => 3,
                0xF0..=0xF4 => 4,
                _ => 1,
            };
            let decoded = rest
                .get(..len)
                .and_then(|s| std::str::from_utf8(s).ok())
                .and_then(|s| s.chars().next());
            match decoded {
                Some(c) => {
                    out.push(fold_char(c));
                    rest = &rest[len..];
                }
                None => {
                    out.push(INVALID);
                    rest = &rest[1..];
                }
            }
        }
    }
}

/// Length of the leading ASCII run.
fn ascii_len(s: &[u8]) -> usize {
    const CHUNK: usize = 32;
    let whole = s
        .as_chunks::<CHUNK>()
        .0
        .iter()
        .take_while(|c| c.iter().fold(0, |acc, &b| acc | b) < 0x80)
        .count()
        * CHUNK;
    whole + s[whole..].iter().take_while(|b| b.is_ascii()).count()
}
