//! Las piezas de `buscador/` sobre un proyecto abierto.

use std::path::Path;
use std::sync::Arc;
use std::sync::atomic::AtomicBool;
use std::time::Duration;

use find_engine::{Answer, Cut, Engine, Error, Limits, Query, Scope, SymbolDefinitions, Target};
use find_index::{BuildOptions, Identity, Shelf, State};
use find_source::{HasStore, Source, StoreSource};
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

/// Un índice abierto.
pub(super) struct Motor {
    motor: Engine<StoreSource<Fuente>>,
    proyecto: Arc<Project>,
    indexado: u32,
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

/// `None` si no hay índice que sirva: falta, es de otro proyecto o de otra historia, o está dañado.
pub(super) fn abrir(carpeta: &Path, proyecto: &Arc<Project>) -> Option<Motor> {
    let fuente = StoreSource::new(Fuente(proyecto.clone())).ok()?;
    let Ok(State::Ready(indice)) = Shelf::open(carpeta, &identidad(proyecto), &fuente) else {
        return None;
    };
    let indexado = indice.tip();
    Some(Motor {
        motor: Engine::new(indice, fuente).ok()?,
        proyecto: proyecto.clone(),
        indexado,
    })
}

/// Pone el índice al día y devuelve lo que ocupa el texto de la punta. Con `parar` vuelve antes, y lo que ya
/// estaba guardado sigue sirviendo.
pub(super) fn actualizar(
    carpeta: &Path,
    proyecto: &Arc<Project>,
    parar: &AtomicBool,
) -> anyhow::Result<u64> {
    let fuente = StoreSource::new(Fuente(proyecto.clone()))?;
    let opciones = BuildOptions {
        threads: HILOS,
        definitions: Some(&SymbolDefinitions),
        ..BuildOptions::default()
    };
    if !Shelf::update(carpeta, &fuente, &identidad(proyecto), opciones, parar)? {
        return Ok(0);
    }
    Ok(fuente.files(fuente.tip())?.iter().map(|f| f.2).sum())
}

impl Motor {
    /// El proyecto del que es.
    pub(super) fn de(&self) -> &Arc<Project> {
        &self.proyecto
    }

    /// Hasta qué cambio llega el índice.
    pub(super) fn indexado(&self) -> u32 {
        self.indexado
    }

    pub(super) fn buscar(
        &self,
        pedido: &Pedido,
        at: u32,
        abandonar: &dyn Fn() -> bool,
    ) -> Result<Value, Fallo> {
        let consulta = Query {
            pattern: pedido.query.clone(),
            regex: pedido.regex,
            case: pedido.case,
            word: pedido.word,
            include: pedido.include.clone(),
            exclude: pedido.exclude.clone(),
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
            deadline: Duration::from_millis(pedido.deadline_ms),
            threads: HILOS,
            ..Limits::default()
        };
        // La red solo deja llegar aquí a quien tiene `read` sobre el proyecto: no hay rutas que ocultarle.
        let ve = Scope { hides: None };
        match self.motor.search(&consulta, &topes, &ve, abandonar) {
            Ok(respuesta) => Ok(escribir(respuesta)),
            Err(e) => Err(match e.downcast_ref::<Error>() {
                Some(Error::Pattern | Error::Glob) => Fallo::Pedido,
                Some(Error::Damaged) => Fallo::Danado,
                _ => Fallo::Lectura,
            }),
        }
    }
}

fn escribir(r: Answer) -> Value {
    let archivos: Vec<Value> = r
        .files
        .into_iter()
        .map(|a| {
            let lineas: Vec<Value> = a
                .lines
                .into_iter()
                .map(|l| json!({"n": l.n, "text": l.text, "spans": l.spans, "clipped": l.clipped}))
                .collect();
            let mut archivo = json!({"path": a.path, "tx": a.tx, "lines": lineas, "more": a.more});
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
    json!({"state": "ready", "at": r.at, "files": archivos, "cut": corte, "next": r.next})
}
