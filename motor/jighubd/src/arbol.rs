//! `tree_files`: todos los archivos del árbol de un `@N` en páginas, sin una llamada a `tree` por carpeta.
//!
//! Se engancha como `code_search`: pasa por las mismas comprobaciones que `tree` (`net::policy`) y esconde las mismas
//! rutas. De una oculta no sale nada, tampoco en el cursor ni en cuántas páginas hay.

use std::collections::HashMap;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError, Weak};

use jig_server::{Hidden, Leave, Project, Server, error_value};
use jig_types::{EntryKind, ErrorCode, JigError, Manifest, TxId, msg};
use serde_json::{Value, json};

/// La operación de red.
pub(crate) const LISTA: &str = "tree_files";

/// Lo que ocupa como mucho una página, aproximadamente.
const PAGINA: usize = 1 << 20;

/// Cuántas entradas suman como mucho las tablas de [`ultimos`] que se guardan.
const GUARDADAS: usize = 1 << 20;

/// El último cambio de cada entrada de un árbol, en el orden del árbol.
type Tabla = Arc<Vec<u64>>;

/// Para que las páginas siguientes no vuelvan a leer la historia; la más reciente, al final. Con la última página se
/// suelta: en reposo no queda nada.
static TABLAS: Mutex<Vec<(Weak<Project>, u64, Tabla)>> = Mutex::new(Vec::new());

/// Atiende una petición ya autorizada.
pub(crate) fn responder(server: &Server, request: &Value, se_fue: &Leave) -> Value {
    let _lang = jig_types::lang::enter(jig_types::lang::of_request(request));
    match listar(server, &request["args"], se_fue) {
        Ok(result) => json!({"id": request["id"], "ok": true, "result": result}),
        Err(e) => json!({"id": request["id"], "ok": false, "error": error_value(&e)}),
    }
}

fn listar(server: &Server, args: &Value, se_fue: &Leave) -> Result<Value, JigError> {
    let proyecto = args["project"]
        .as_str()
        .ok_or_else(|| JigError::missing_argument("project"))?;
    let tronco = match args["trunk"].as_str() {
        Some(tronco) => server.trunk_project(proyecto, tronco)?,
        None => server.project(proyecto)?,
    };
    let pedido = match &args["tx"] {
        Value::Null => None,
        tx => Some(tx.as_u64().ok_or_else(|| {
            JigError::invalid(msg!(es: "'tx' es un número", en: "'tx' is a number").get())
        })?),
    };
    let at = tronco.tx_id(pedido)?;
    // Como `tree`: solo a quien lee porque el proyecto es público se le esconde algo.
    let ocultas = if args["public_view"] == true {
        tronco.hidden(&[at])?
    } else {
        Hidden::default()
    };
    let arbol = tronco.store.manifest_at(at)?;
    let tabla = tabla(&tronco, at.0, &arbol, se_fue)?;
    // No se llama `after`: la red leería la ruta como si nombrara un cambio.
    let desde = args["cursor"].as_str().unwrap_or("");
    // El árbol va en el orden de los bytes de la ruta entera.
    let entradas = arbol
        .entries
        .iter()
        .zip(tabla.iter())
        .skip_while(|((ruta, _), _)| ruta.as_str() <= desde);
    let (mut archivos, mut ocupado, mut ultima, mut sigue) = (Vec::new(), 0, "", None);
    for ((ruta, entrada), cambio) in entradas {
        let ruta = ruta.as_str();
        if !matches!(entrada.kind, EntryKind::File { .. }) || ocultas.hides(ruta) {
            continue;
        }
        if ocupado >= PAGINA {
            sigue = Some(ultima);
            break;
        }
        // La huella y las cifras.
        ocupado += ruta.len() + 90;
        ultima = ruta;
        archivos.push(json!([ruta, entrada.hash, entrada.size, cambio]));
    }
    if sigue.is_none() {
        guardadas().retain(|g| !es_de(g, &tronco, at.0));
    }
    Ok(json!({"tx": at.0, "files": archivos, "next": sigue}))
}

fn guardadas() -> MutexGuard<'static, Vec<(Weak<Project>, u64, Tabla)>> {
    TABLAS.lock().unwrap_or_else(PoisonError::into_inner)
}

fn es_de((de, n, _): &(Weak<Project>, u64, Tabla), tronco: &Arc<Project>, at: u64) -> bool {
    *n == at && std::ptr::eq(de.as_ptr(), Arc::as_ptr(tronco))
}

fn tabla(
    tronco: &Arc<Project>,
    at: u64,
    arbol: &Manifest,
    se_fue: &Leave,
) -> Result<Tabla, JigError> {
    if let Some((.., tabla)) = guardadas().iter().find(|g| es_de(g, tronco, at)) {
        return Ok(tabla.clone());
    }
    let nueva = Arc::new(ultimos(tronco, at, arbol, se_fue)?);
    let mut todas = guardadas();
    todas.retain(|g| g.0.strong_count() > 0 && !es_de(g, tronco, at));
    todas.push((Arc::downgrade(tronco), at, nueva.clone()));
    while todas.iter().map(|g| g.2.len()).sum::<usize>() > GUARDADAS {
        todas.remove(0);
    }
    Ok(nueva)
}

/// El último cambio hasta `@at` que tocó cada archivo, como el `last_tx` de `tree`. Se lee la historia hacia atrás, un
/// cambio cada vez, hasta tenerlos todos.
fn ultimos(
    tronco: &Project,
    at: u64,
    arbol: &Manifest,
    se_fue: &Leave,
) -> Result<Vec<u64>, JigError> {
    let mut faltan: HashMap<&str, usize> = arbol
        .entries
        .iter()
        .enumerate()
        .filter(|(_, (_, e))| matches!(e.kind, EntryKind::File { .. }))
        .map(|(i, (ruta, _))| (ruta.as_str(), i))
        .collect();
    let mut ultimos = vec![0; arbol.entries.len()];
    for tx in (1..=at).rev() {
        if faltan.is_empty() {
            break;
        }
        if tx % 256 == 0 && se_fue.left() {
            return Err(JigError::new(
                ErrorCode::Unavailable,
                msg!(es: "la lectura se abandonó", en: "the read was abandoned").get(),
            ));
        }
        for cambio in tronco.store.record(TxId(tx))?.changes {
            if let Some(i) = faltan.remove(cambio.path.as_str()) {
                ultimos[i] = tx;
            }
        }
    }
    Ok(ultimos)
}
