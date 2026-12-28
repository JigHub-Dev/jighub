//! Las piezas de `buscador/` sobre un proyecto abierto.

use std::path::Path;
use std::sync::Arc;
use std::sync::atomic::AtomicBool;
use std::time::Duration;

use find_engine::{Answer, Cut, Engine, Error, Limits, Query, Scope, SymbolDefinitions, Target};
use find_index::{BuildOptions, Identity, Index, Shelf, State};
use find_source::{HasStore, LARGEST, Source, StoreSource};
use jig_server::Project;
use serde_json::{Value, json};

use super::args::{Clase, Pedido};

const HILOS: usize = 2;
/// Lo que ocupan los resultados; lo que falta hasta 1 MiB es para lo que envuelve.
const RESULTADOS: usize = 900 << 10;

/// El proyecto abierto, como lo leen las piezas.
struct Fuente(Arc<Project>);

impl HasStore for Fuente {
    fn store(&self) -> &jig_store::Store {
        &self.0.store
    }
}

pub(super) fn identidad(proyecto: &Project) -> Identity {
    let info = proyecto.store.info();
    Identity {
        id: info.project_id.clone().unwrap_or_default(),
        created_ms: info.created_unix_ms,
    }
}

/// Lo que contesta las búsquedas de un tronco, con índice o sin él.
pub(super) struct Motor {
    motor: Engine<StoreSource<Fuente>>,
    proyecto: Arc<Project>,
    indexado: Option<u32>,
}

/// Por qué no hubo respuesta.
pub(super) enum Fallo {
    /// Lo pedido no vale.
    Pedido,
    /// El índice o el proyecto no se pudieron leer.
    Lectura,
    /// El índice hay que tirarlo.
    Danado,
}

fn fuente(proyecto: &Arc<Project>) -> Option<StoreSource<Fuente>> {
    StoreSource::new(Fuente(proyecto.clone())).ok()
}

/// `None` si no hay índice que sirva: falta, es de otro proyecto o de otra historia, o está dañado.
fn indice(carpeta: &Path, proyecto: &Arc<Project>, fuente: &StoreSource<Fuente>) -> Option<Index> {
    match Shelf::open(carpeta, &identidad(proyecto), fuente) {
        Ok(State::Ready(indice)) => Some(indice),
        _ => None,
    }
}

/// El tronco principal con su índice.
pub(super) fn abrir(carpeta: &Path, proyecto: &Arc<Project>) -> Option<Motor> {
    let fuente = fuente(proyecto)?;
    let indice = indice(carpeta, proyecto, &fuente)?;
    let indexado = Some(indice.tip());
    Some(Motor {
        motor: Engine::new(indice, fuente).ok()?,
        proyecto: proyecto.clone(),
        indexado,
    })
}

/// Otro tronco con el índice de `principal`, que vale por contenido.
pub(super) fn ajeno(carpeta: &Path, principal: &Arc<Project>, tronco: &Arc<Project>) -> Option<Motor> {
    if identidad(principal) != identidad(tronco) {
        return None;
    }
    let indice = indice(carpeta, principal, &fuente(principal)?)?;
    let indexado = Some(indice.tip());
    Some(Motor {
        motor: Engine::foreign(indice, fuente(tronco)?),
        proyecto: tronco.clone(),
        indexado,
    })
}

/// Sin índice: se leen los archivos.
pub(super) fn directo(proyecto: &Arc<Project>) -> Option<Motor> {
    Some(Motor {
        motor: Engine::direct(fuente(proyecto)?),
        proyecto: proyecto.clone(),
        indexado: None,
    })
}

pub(super) struct Hecho {
    /// Lo que ocupa el texto de la punta.
    pub texto: u64,
    /// Por qué no se pudieron sacar definiciones, si no se pudo: el índice queda con el texto.
    pub sin_definiciones: Option<String>,
}

/// Pone el índice al día. Con `parar` vuelve antes, y lo que ya estaba guardado sigue sirviendo.
pub(super) fn actualizar(
    carpeta: &Path,
    proyecto: &Arc<Project>,
    parar: &AtomicBool,
) -> anyhow::Result<Hecho> {
    let fuente = StoreSource::new(Fuente(proyecto.clone()))?;
    let opciones = BuildOptions {
        threads: HILOS,
        definitions: Some(&SymbolDefinitions(parar)),
        ..BuildOptions::default()
    };
    let sin_definiciones =
        match Shelf::update(carpeta, &fuente, &identidad(proyecto), opciones, parar) {
            Ok(true) => None,
            Ok(false) => {
                return Ok(Hecho {
                    texto: 0,
                    sin_definiciones: None,
                });
            }
            Err(e) if matches!(e.downcast_ref(), Some(Error::Definitions)) => {
                Some(format!("{:#}", e.root_cause()))
            }
            Err(e) => return Err(e),
        };
    // Lo que no se busca tampoco está en el índice.
    let tamanos = fuente.files(fuente.tip())?.into_iter().map(|f| f.2);
    Ok(Hecho {
        texto: tamanos.filter(|&t| t <= LARGEST).sum(),
        sin_definiciones,
    })
}

impl Motor {
    /// El proyecto del que es.
    pub(super) fn de(&self) -> &Arc<Project> {
        &self.proyecto
    }

    /// Hasta qué cambio de principal llega su índice; `None` sin índice.
    pub(super) fn indexado(&self) -> Option<u32> {
        self.indexado
    }

    pub(super) fn buscar(
        &self,
        pedido: &Pedido,
        at: u32,
        plazo: Duration,
        abandonar: &dyn Fn() -> bool,
    ) -> Result<Answer, Fallo> {
        let consulta = Query {
            pattern: pedido.query.clone(),
            regex: pedido.regex,
            case: pedido.case,
            word: pedido.word,
            include: pedido.include.clone(),
            exclude: pedido.exclude.clone(),
            paths: pedido.paths.clone(),
            all: pedido.all.clone(),
            none: pedido.none.clone(),
            kind: match pedido.kind {
                Clase::Text => Target::Text,
                Clase::Definitions => Target::Definitions,
            },
            at: Some(at),
            after: pedido.after.clone(),
        };
        let topes = Limits {
            max_files: pedido.max_files as usize,
            max_lines: pedido.max_lines as usize,
            per_file: pedido.per_file as usize,
            context: pedido.context as u32,
            max_bytes: RESULTADOS,
            deadline: plazo,
            totals: pedido.totals,
            threads: HILOS,
            ..Limits::default()
        };
        // La red solo deja llegar aquí a quien tiene `read` sobre el proyecto: no hay rutas que ocultarle.
        let ve = Scope { hides: None };
        self.motor
            .search(&consulta, &topes, &ve, abandonar)
            .map_err(|e| match e.downcast_ref::<Error>() {
                Some(Error::Pattern | Error::Glob) => Fallo::Pedido,
                Some(Error::Damaged) => Fallo::Danado,
                _ => Fallo::Lectura,
            })
    }
}

/// La respuesta de `code_search`; `indexed` dice si se hizo con índice.
pub(super) fn escribir(r: Answer, indexed: bool) -> Value {
    let archivos: Vec<Value> = r
        .files
        .into_iter()
        .map(|a| {
            let lineas: Vec<Value> = a
                .lines
                .into_iter()
                .map(|l| {
                    let mut linea = json!({"n": l.n, "text": l.text, "spans": l.spans, "clipped": l.clipped});
                    if l.matches > 0 {
                        linea["matches"] = l.matches.into();
                    }
                    linea
                })
                .collect();
            let mut archivo = json!({"path": a.path, "tx": a.tx, "lines": lineas, "more": a.more});
            if let Some(total) = a.total {
                archivo["total"] = json!({"lines": total.lines, "matches": total.matches});
            }
            if !a.defs.is_empty() {
                let definiciones = a.defs.into_iter().map(|d| {
                    json!({"name": d.name, "kind": format!("{:?}", d.kind).to_lowercase(), "start": d.start,
                           "end": d.end, "text": d.text, "clipped": d.clipped})
                });
                archivo["defs"] = definiciones.collect();
            }
            archivo
        })
        .collect();
    let corte = r.cut.map(|c| match c {
        Cut::Files => "files",
        Cut::Lines => "lines",
        Cut::Bytes => "bytes",
        Cut::Read => "read",
        Cut::Time => "time",
    });
    json!({"state": "ready", "indexed": indexed, "at": r.at, "files": archivos, "cut": corte, "next": r.next})
}
