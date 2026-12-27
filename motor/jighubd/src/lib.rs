#![forbid(unsafe_code)]
//! `jighubd`: el servidor de jig que usa jighub. El motor del tronco es la biblioteca de jig, abierta solo para
//! alojar (sin carpetas de trabajo ni comandos de ningún proyecto), y la red de muchas personas es de aquí (`net`).
//!
//! Comparte con el `jigd` de una persona el hogar, el socket, `jigd.toml` y los argumentos: cambiar de uno a otro
//! es cambiar el binario.

mod arbol;
pub mod buscador;
mod enganche;
mod net;

use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use jig_server::{DEFAULT_MAX_CONNECTIONS, DEFAULT_READ_TIMEOUT, EngineConfig, ServerPolicy};
use jig_types::JigError;

pub use enganche::Buscador;
pub use jig_server::Server;

/// La marca que el guion de instalación busca dentro del binario antes de ponerlo en servicio.
pub const MARCA: &str = "jighubd:no-ejecuta-comandos-de-proyecto";

/// El `@N` de jig con el que se compiló; lo pone el guion que compila en `JIGHUBD_JIG_N`.
pub const JIG_N: Option<&str> = option_env!("JIGHUBD_JIG_N");

/// Lo que se dice en la línea de órdenes, con los valores por omisión de `jigd`.
#[derive(Debug, Clone)]
pub struct Ajustes {
    pub home: PathBuf,
    /// El motor lo pide, pero un servidor que solo aloja no crea nada en él.
    pub work: PathBuf,
    pub read_timeout: Duration,
    pub max_connections: usize,
    pub replan_limit: Option<usize>,
    pub activity_max_bytes: Option<u64>,
    pub net_config: Option<PathBuf>,
}

impl Ajustes {
    pub fn new(home: PathBuf, work: PathBuf) -> Ajustes {
        Ajustes {
            home,
            work,
            read_timeout: DEFAULT_READ_TIMEOUT,
            max_connections: DEFAULT_MAX_CONNECTIONS,
            replan_limit: None,
            activity_max_bytes: None,
            net_config: None,
        }
    }
}

/// Abre el hogar para alojar. Del `jigd.toml` se lee lo mismo que en `jigd`, salvo `[server] host_only` (aquí
/// siempre lo es), `projects_widen_filter` (nunca), `[resolver]` y `[projects.*.sandbox]` (no corre nada).
pub fn abrir(a: &Ajustes) -> Result<Arc<Server>, JigError> {
    let file = a.net_config.as_deref();
    // `[memory]`: los topes de lo que el motor guarda ya leído, para todos los proyectos juntos.
    let (manifests, indexes) = jig_server::load_memory(&a.home, file)?;
    jig_server::set_memory_limits(manifests, indexes);
    let policy = ServerPolicy {
        host_only: true,
        projects_widen_filter: false,
        intake: jig_server::load_intake(&a.home, file)?,
        delegates: jig_server::load_delegates(&a.home, file)?,
        trust_own_org_runners: jig_server::load_trust_own_org_runners(&a.home, file)?,
        unconfined: Default::default(),
    };
    let mut cfg = EngineConfig::new(a.home.clone(), a.work.clone());
    cfg.policy = policy;
    cfg.auto_gc = jig_server::load_auto_gc(&a.home, file)?;
    cfg.delete_backups = jig_server::load_delete_backups(&a.home, file)?;
    cfg.read_timeout = a.read_timeout;
    cfg.max_connections = a.max_connections;
    cfg.replan_limit = a.replan_limit;
    cfg.activity_max_bytes = a.activity_max_bytes;
    Server::open_hosting(cfg)
}

/// Los oyentes de red que quedaron abiertos: `(HTTPS, HTTP para un proxy)`.
pub type Oyentes = (Option<SocketAddr>, Option<SocketAddr>);

/// Sirve la red si `jigd.toml` tiene `[net]`; `None` si no. Una configuración mala es un error: mejor no arrancar
/// que servir sin la red que alguien cree encendida, o con otra. `buscador` atiende `code_search`; sin él, es una operación
/// que no existe.
pub fn servir_red(
    server: &Arc<Server>,
    home: &Path,
    net_config: Option<&Path>,
    buscador: Option<Arc<dyn Buscador>>,
) -> Result<Option<Oyentes>, JigError> {
    let Some(cfg) = net::load_net_config(home, net_config)? else {
        return Ok(None);
    };
    let oyentes = net::start(server, home, cfg, buscador.clone())?;
    if let Some(buscador) = buscador {
        enganche::avisar(server, buscador)?;
    }
    Ok(Some(oyentes))
}

// Lo que el código de red pide por los nombres que tenía dentro de `jig-server`: así su copia queda casi igual y
// se puede comparar con la original.
mod answer {
    use std::time::Duration;

    pub(crate) use jig_server::collect_answer as collect;

    /// Lo mínimo que tiene que avanzar una respuesta grande en cada ventana, si `[net.limits]` no lo dice. Copia de
    /// `jig-server` (allí son privadas).
    pub(crate) const WINDOW: Duration = Duration::from_secs(60);
    pub(crate) const MIN_BYTES: u64 = 16 * 1024;
}

mod caller {
    pub(crate) use jig_server::{Caller, Person};
}

mod events {
    pub(crate) use jig_server::{DELETED_KEPT, Leave, cut, deletions, news, news_past, stamp};
}

mod project {
    pub(crate) use jig_server::Project;
}

mod server {
    #[cfg(test)]
    pub(crate) use jig_server::OPERATIONS;
    pub(crate) use jig_server::{Server, error_value};
}

mod writer {
    pub(crate) use jig_server::with_token;
    use jig_types::{ErrorCode, JigError, msg};
    use serde_json::json;

    /// La negativa a una escritura cuyo token ya no vale, antes de atenderla. Copia de `jig-server` (allí es privada).
    pub(crate) fn lapsed(reason: &str) -> JigError {
        JigError::new(
            ErrorCode::Unauthenticated,
            msg!(
                es: "el token dejó de valer antes de aplicar el cambio: renuévalo y repite la misma petición",
                en: "the token stopped being valid before the change was applied: renew it and repeat the same request"
            )
            .get(),
        )
        .with_details(json!({"reason": reason}))
    }
}

mod markers_ops {
    pub(crate) use jig_server::{REF_KEYS, is_ref_key};
}

mod redact {
    pub(crate) use jig_server::redact::{root_agent, value};
}

mod autogc {
    pub(crate) use jig_server::AutoGc;
}

mod usage {
    pub(crate) use jig_server::Intake;
}

mod copy_slots {
    pub(crate) use jig_server::CopyCaps;
}

mod dossier {
    pub(crate) mod logq {
        use serde_json::Value;

        use crate::util::Args;

        /// Las claves que convierten un `log` en una consulta, que cuesta más a quien lee con token. Sin token solo cuestan
        /// más `text` y `task` (`scope::anonymous_cost`).
        const QUERY_KEYS: [&str; 10] = [
            "before",
            "after",
            "order",
            "human",
            "responsible",
            "task",
            "kind",
            "until",
            "text",
            "count",
        ];

        pub(crate) fn wants_query(args: &Args<'_>) -> bool {
            let given = |k: &str| args.0.get(k).is_some_and(|v| !v.is_null());
            let text = |k: &str| args.0.get(k).is_some_and(Value::is_string);
            QUERY_KEYS.iter().any(|k| given(k))
                || text("from")
                || text("to")
                || (given("from") || given("to"))
                    && ["path", "agent", "since"].iter().any(|k| given(k))
        }
    }
}

mod util {
    use std::sync::{Mutex, MutexGuard};

    use jig_types::JigError;
    use serde_json::Value;

    pub use jig_server::NET_CONFIG_FILE;

    pub(crate) type Result<T> = std::result::Result<T, JigError>;

    pub(crate) fn lock<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
        m.lock().unwrap_or_else(|e| e.into_inner())
    }

    pub(crate) struct Args<'a>(pub &'a Value);
}
