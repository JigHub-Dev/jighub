//! Lo que admite `code_search`, con sus topes.

use jig_types::{JigError, msg};
use serde::Deserialize;
use serde_json::Value;

const CONSULTA: usize = 500;
const EXPRESION: usize = 64 << 10;
const RUTAS: usize = 5000;
const RUTAS_BYTES: usize = 1 << 20;
const TEXTOS: usize = 10;
const TEXTO: usize = 200;
const GLOBS: usize = 10;
const GLOB: usize = 200;
/// Una ruta no pasa de esto.
const CURSOR: usize = 4096;

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub(super) enum Clase {
    #[default]
    Text,
    Definitions,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Crudo {
    // Con estos dos `enganche` ya abrió el tronco.
    #[serde(default, rename = "project")]
    _project: Option<String>,
    #[serde(default, rename = "trunk")]
    _trunk: Option<String>,
    at: Option<u64>,
    query: String,
    #[serde(default)]
    regex: bool,
    #[serde(default)]
    case: bool,
    #[serde(default)]
    word: bool,
    #[serde(default)]
    include: Vec<String>,
    #[serde(default)]
    exclude: Vec<String>,
    #[serde(default)]
    paths: Vec<String>,
    #[serde(default)]
    all: Vec<String>,
    #[serde(default)]
    none: Vec<String>,
    #[serde(default)]
    kind: Clase,
    max_files: Option<u64>,
    max_lines: Option<u64>,
    per_file: Option<u64>,
    context: Option<u64>,
    #[serde(default)]
    totals: bool,
    after: Option<String>,
    deadline_ms: Option<u64>,
}

pub(super) struct Pedido {
    pub at: Option<u64>,
    pub query: String,
    pub regex: bool,
    pub case: bool,
    pub word: bool,
    pub include: Vec<String>,
    pub exclude: Vec<String>,
    pub paths: Vec<String>,
    pub all: Vec<String>,
    pub none: Vec<String>,
    pub kind: Clase,
    pub max_files: u64,
    pub max_lines: u64,
    pub per_file: u64,
    pub context: u64,
    pub totals: bool,
    pub after: Option<String>,
    pub deadline_ms: u64,
}

fn mal() -> JigError {
    JigError::invalid(
        msg!(
            es: "argumentos de búsqueda no válidos: un campo desconocido, de otro tipo o fuera de sus topes",
            en: "invalid search arguments: a field that is unknown, of another type or out of bounds"
        )
        .get(),
    )
}

pub(super) fn leer(args: &Value) -> Result<Pedido, JigError> {
    // El error de serde cita lo recibido: no se pasa.
    let c = Crudo::deserialize(args).map_err(|_| mal())?;
    let globs = c.include.iter().chain(&c.exclude);
    if c.query.is_empty()
        || c.query.len() > if c.regex { EXPRESION } else { CONSULTA }
        || c.paths.len() > RUTAS
        || c.paths.iter().map(String::len).sum::<usize>() > RUTAS_BYTES
        || c.all.len() > TEXTOS
        || c.none.len() > TEXTOS
        || c.all.iter().chain(&c.none).any(|t| t.is_empty() || t.len() > TEXTO)
        || c.include.len() > GLOBS
        || c.exclude.len() > GLOBS
        || globs.into_iter().any(|g| g.is_empty() || g.len() > GLOB)
        || c.after.as_ref().is_some_and(|a| a.len() > CURSOR)
    {
        return Err(mal());
    }
    let tope = |v: Option<u64>, omision: u64, minimo: u64, maximo: u64| match v {
        None => Ok(omision),
        Some(v) if (minimo..=maximo).contains(&v) => Ok(v),
        Some(_) => Err(mal()),
    };
    Ok(Pedido {
        at: c.at,
        max_files: tope(c.max_files, 50, 1, 200)?,
        max_lines: tope(c.max_lines, 200, 1, 1000)?,
        per_file: tope(c.per_file, 20, 1, 500)?,
        context: tope(c.context, 0, 0, 5)?,
        deadline_ms: tope(c.deadline_ms, 3000, 1, 10_000)?,
        query: c.query,
        regex: c.regex,
        case: c.case,
        word: c.word,
        include: c.include,
        exclude: c.exclude,
        paths: c.paths,
        all: c.all,
        none: c.none,
        kind: c.kind,
        totals: c.totals,
        after: c.after,
    })
}
