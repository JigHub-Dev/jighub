//! What a content defines: for the index's definition terms and places, and back from them.

use std::io::{self, ErrorKind};
use std::sync::atomic::AtomicBool;

use find_index::{Definitions, Place, Worker};
use find_symbols::{Def, Extractor, Kind, Lang, Status};

use crate::Error;

/// The kinds by the byte the index keeps for each.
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

fn code(kind: Kind) -> u8 {
    match kind {
        Kind::Function => 0,
        Kind::Method => 1,
        Kind::Struct => 2,
        Kind::Class => 3,
        Kind::Enum => 4,
        Kind::Trait => 5,
        Kind::Interface => 6,
        Kind::Type => 7,
        Kind::Const => 8,
        Kind::Var => 9,
        Kind::Macro => 10,
        Kind::Module => 11,
        Kind::Field => 12,
    }
}

/// The definitions as answers list them: by the line of the name.
pub(crate) fn parse(
    extractor: &mut Extractor,
    lang: Lang,
    content: &[u8],
    stop: &AtomicBool,
) -> io::Result<Vec<Def>> {
    let mut defs = extractor.defs(lang, content, stop)?;
    if extractor.status() == Status::TooLarge {
        return Ok(Vec::new());
    }
    defs.sort_by_key(|d| d.name_line);
    Ok(defs)
}

/// What `parse` gave, from the places the index kept of it. Lines of names and parents are not kept.
pub(crate) fn stored(content: &[u8], places: &[Place]) -> Result<Vec<Def>, Error> {
    let lines = content.iter().filter(|&&b| b == b'\n').count() + 1;
    let def = |p: &Place| -> Option<Def> {
        let end = p.at.checked_add(p.len)?;
        let name = content.get(p.at as usize..end as usize)?;
        (p.last_line as usize <= lines).then_some(())?;
        Some(Def {
            name: String::from_utf8_lossy(name).into_owned(),
            kind: *KINDS.get(usize::from(p.kind))?,
            name_bytes: p.at..end,
            name_line: 0,
            start_line: p.first_line,
            end_line: p.last_line,
            parent: None,
        })
    };
    places.iter().map(|p| def(p).ok_or(Error::Damaged)).collect()
}

/// Definitions as `find-symbols` sees them. The flag is that of who builds, so that a file is not waited for.
/// Without a process to take them out the error is `Error::Definitions`, and the index has the text already.
pub struct SymbolDefinitions<'a>(pub &'a AtomicBool);

impl Definitions for SymbolDefinitions<'_> {
    fn version(&self) -> u32 {
        2
    }

    fn worker(&self) -> Worker<'_> {
        let mut extractor = Extractor::new();
        Box::new(move |path, content, places| {
            let first = content.split(|&b| b == b'\n').next().unwrap_or_default();
            if let Some(lang) = Lang::of(path, first) {
                let defs = parse(&mut extractor, lang, content, self.0)
                    .map_err(|e| match e.kind() {
                        ErrorKind::Interrupted => e.into(),
                        _ => anyhow::Error::new(e).context(Error::Definitions),
                    })?;
                places.extend(defs.into_iter().map(|d| Place {
                    at: d.name_bytes.start,
                    len: d.name_bytes.end - d.name_bytes.start,
                    first_line: d.start_line,
                    last_line: d.end_line,
                    kind: code(d.kind),
                }));
            }
            Ok(())
        })
    }
}
