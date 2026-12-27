//! Por donde se engancha el buscador de código: qué le cuenta el motor y cómo llega una búsqueda hasta él.
//!
//! El buscador no decide quién ve qué. `code_search` es una lectura más de la red: pasa por la misma comprobación que
//! `cat` (`net::policy::prepare`), sobre un solo proyecto, y aquí solo llega lo que ya puede leer quien pregunta.

use std::collections::HashMap;
use std::sync::Arc;

use jig_server::{Leave, Project, Server, error_value, news};
use jig_types::JigError;
use serde_json::{Value, json};
use tokio::sync::broadcast::error::RecvError;

/// La operación de red que atiende un [`Buscador`].
pub(crate) const BUSCAR: &str = "code_search";

/// Lo que el motor pide a un buscador. Los avisos llegan todos por el mismo hilo, de uno en uno: hay que volver pronto y
/// trabajar en otro.
pub trait Buscador: Send + Sync {
    /// La punta de un tronco se movió. Puede llegar una sola vez por varios cambios seguidos: vale la punta de ahora.
    fn cambio(&self, tronco: &Arc<Project>);

    /// Hay que mirarlo todo: al arrancar, cuando se borró algún proyecto y cuando se perdieron avisos. `troncos` son los
    /// que existen; lo guardado de cualquier otro sobra. Un proyecto borrado y creado otra vez con el mismo nombre es otro.
    fn repasar(&self, troncos: &[Arc<Project>]);

    /// Busca en un tronco que quien pregunta puede leer. `args` es lo que mandó, sin comprobar. `se_fue` dice si ya
    /// no espera la respuesta.
    fn buscar(
        &self,
        tronco: &Arc<Project>,
        args: &Value,
        se_fue: &Leave,
    ) -> Result<Value, JigError>;
}

/// Empieza a contarle al buscador lo que pasa. El hilo se queda mientras viva el proceso y no retiene el servidor.
pub(crate) fn avisar(server: &Arc<Server>, buscador: Arc<dyn Buscador>) -> std::io::Result<()> {
    // Antes de mirar los troncos: lo que entre mientras se miran queda en la cola.
    let mut avisos = news();
    let server = Arc::downgrade(server);
    let seguir = move || {
        let mut puntas = HashMap::new();
        let mut todo = true;
        loop {
            {
                let Some(server) = server.upgrade() else {
                    return;
                };
                if std::mem::take(&mut todo) {
                    let troncos = vivos(&server);
                    puntas = troncos.iter().map(|t| (t.name.clone(), t.tip())).collect();
                    buscador.repasar(&troncos);
                }
            }
            let instancia = match avisos.blocking_recv() {
                Ok(instancia) => instancia,
                Err(RecvError::Lagged(_)) => {
                    todo = true;
                    continue;
                }
                Err(RecvError::Closed) => return,
            };
            // Un borrado no dice de quién.
            if instancia.is_empty() {
                todo = true;
                continue;
            }
            let Some(server) = server.upgrade() else {
                return;
            };
            // Casi todos los avisos son de carpetas y agentes: solo cuenta que la punta se moviera.
            if let Ok(tronco) = server.project(&instancia)
                && !tronco.is_retired()
                && puntas.insert(tronco.name.clone(), tronco.tip()) != Some(tronco.tip())
            {
                buscador.cambio(&tronco);
            }
        }
    };
    std::thread::Builder::new()
        .name("jighub-avisos".into())
        .spawn(seguir)?;
    Ok(())
}

fn vivos(server: &Server) -> Vec<Arc<Project>> {
    let mut troncos = server.all_instances();
    troncos.retain(|t| !t.is_retired());
    troncos
}

/// Atiende una petición de [`BUSCAR`] ya autorizada.
pub(crate) fn responder(
    buscador: Option<&dyn Buscador>,
    server: &Server,
    request: &Value,
    se_fue: &Leave,
) -> Value {
    let _lang = jig_types::lang::enter(jig_types::lang::of_request(request));
    match buscar(buscador, server, &request["args"], se_fue) {
        Ok(result) => json!({"id": request["id"], "ok": true, "result": result}),
        Err(e) => json!({"id": request["id"], "ok": false, "error": error_value(&e)}),
    }
}

fn buscar(
    buscador: Option<&dyn Buscador>,
    server: &Server,
    args: &Value,
    se_fue: &Leave,
) -> Result<Value, JigError> {
    let buscador = buscador.ok_or_else(|| JigError::unknown_op(BUSCAR))?;
    let proyecto = args["project"]
        .as_str()
        .ok_or_else(|| JigError::missing_argument("project"))?;
    let tronco = match args["trunk"].as_str() {
        Some(tronco) => server.trunk_project(proyecto, tronco)?,
        None => server.project(proyecto)?,
    };
    if tronco.is_retired() {
        return Err(JigError::not_found(jig_types::tr!(
            es: "el proyecto {proyecto} no existe",
            en: "project {proyecto} does not exist"
        )));
    }
    buscador.buscar(&tronco, args, se_fue)
}
