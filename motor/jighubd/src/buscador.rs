//! El buscador de código: un índice por proyecto en `<home>/code-index/<proyecto>`, construido por un solo hilo de
//! fondo, y búsquedas con topes sobre un proyecto que ya llega abierto y autorizado (`enganche`).
//!
//! Nada de lo buscado se guarda ni se registra, y un fallo de aquí nunca llega a quien escribe en el proyecto.

mod args;
mod fondo;
mod motor;

use std::collections::{HashMap, HashSet, VecDeque};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Condvar, Mutex, MutexGuard, Weak};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use find_index::Identity;
use jig_server::{Leave, Project};
use jig_types::trunk::PRINCIPAL;
use jig_types::{ErrorCode, JigError, msg};
use serde_json::{Value, json};

use crate::Buscador;

/// La carpeta de los índices, dentro del hogar y fuera de `projects/`.
pub const CARPETA: &str = "code-index";
const BUSQUEDAS: usize = 2;
const ABIERTOS: usize = 4;
const SIN_USO: Duration = Duration::from_secs(60);
/// Con más cambios sin indexar que estos, no se leen a mano.
const RETRASO: u32 = 200;

/// Contadores, sin nada de lo buscado.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Estado {
    pub construcciones: u64,
    pub fallidas: u64,
    /// Índices tirados por pasar el tope de disco.
    pub excedidas: u64,
    pub ultima_ms: u64,
    pub total_ms: u64,
    /// Lo que ocupan los índices construidos desde que arrancó.
    pub bytes: u64,
    /// Queda algo por hacer en el hilo de fondo.
    pub ocupado: bool,
    pub abiertos: usize,
    pub buscando: usize,
}

#[derive(Default)]
struct Cola {
    orden: VecDeque<String>,
    /// De cada uno de `orden`, el tronco que hay que poner al día.
    pendientes: HashMap<String, Weak<Project>>,
    /// Los proyectos que existen: con cada nombre, quién es.
    vistos: HashMap<String, Identity>,
    /// Hasta qué cambio se construyó cada uno.
    construidos: HashMap<String, u64>,
    /// Cuántas veces seguidas falló cada uno y desde cuándo se puede reintentar.
    fallos: HashMap<String, (u32, Instant)>,
    excedidos: HashSet<String>,
    /// Índices que una búsqueda encontró dañados: se tiran antes de rehacerlos.
    danados: HashSet<String>,
    /// Índices de un proyecto que ya no es el de su nombre.
    sobran: HashSet<String>,
    /// Llegó la lista entera: lo que no esté en `vistos` se borra.
    listado: bool,
    trabajando: bool,
}

struct Abierto {
    nombre: String,
    motor: Arc<motor::Motor>,
    usado: Instant,
}

struct Comun {
    carpeta: PathBuf,
    cola: Mutex<Cola>,
    aviso: Condvar,
    abiertos: Mutex<Vec<Abierto>>,
    buscando: AtomicUsize,
    cuentas: Mutex<Estado>,
    bytes: Mutex<HashMap<String, u64>>,
    /// La construcción en curso: cómo pararla y de quién es.
    actual: Mutex<Option<(Arc<AtomicBool>, String, Identity)>>,
    parar: AtomicBool,
}

fn lock<T>(m: &Mutex<T>) -> MutexGuard<'_, T> {
    m.lock().unwrap_or_else(|e| e.into_inner())
}

/// Un hueco de búsqueda; se devuelve al soltarlo.
struct Hueco<'a>(&'a AtomicUsize);

impl Drop for Hueco<'_> {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::SeqCst);
    }
}

/// Solo existe con `JIGHUBD_CODE_SEARCH=true`: sin él no hay ni carpeta ni hilo.
pub struct Indices {
    c: Arc<Comun>,
    hilo: Option<JoinHandle<()>>,
}

impl Indices {
    pub fn nuevo(home: &Path) -> Indices {
        let c = Arc::new(Comun {
            carpeta: home.join(CARPETA),
            cola: Mutex::default(),
            aviso: Condvar::new(),
            abiertos: Mutex::default(),
            buscando: AtomicUsize::new(0),
            cuentas: Mutex::default(),
            bytes: Mutex::default(),
            actual: Mutex::default(),
            parar: AtomicBool::new(false),
        });
        let otro = c.clone();
        // Sin hilo no hay índices y toda búsqueda dice `building`; el servidor sigue.
        let hilo = std::thread::Builder::new()
            .name("jighubd-buscador".into())
            .spawn(move || fondo::correr(&otro))
            .ok();
        Indices { c, hilo }
    }

    pub fn estado(&self) -> Estado {
        let mut e = *lock(&self.c.cuentas);
        e.bytes = lock(&self.c.bytes).values().sum();
        let cola = lock(&self.c.cola);
        e.ocupado =
            cola.trabajando || cola.listado || !cola.sobran.is_empty() || !cola.orden.is_empty();
        drop(cola);
        e.abiertos = lock(&self.c.abiertos).len();
        e.buscando = self.c.buscando.load(Ordering::SeqCst);
        e
    }

    fn apuntar(&self, tronco: &Arc<Project>) {
        let mut cola = lock(&self.c.cola);
        apuntar(&self.c, &mut cola, tronco);
        drop(cola);
        self.c.aviso.notify_all();
    }

    fn hueco(&self) -> Result<Hueco<'_>, JigError> {
        let n = &self.c.buscando;
        n.try_update(Ordering::SeqCst, Ordering::SeqCst, |v| {
            (v < BUSQUEDAS).then_some(v + 1)
        })
        .map_err(|_| {
            JigError::new(
                ErrorCode::Busy,
                msg!(
                    es: "el buscador está ocupado: repite la búsqueda en un momento",
                    en: "the search service is busy: try again in a moment"
                )
                .get(),
            )
            .with_details(json!({"reason": "search_busy", "retry_after_s": 1}))
        })?;
        Ok(Hueco(n))
    }

    fn soltar(&self, nombre: &str) {
        soltar_si(&self.c, |a| a.nombre == nombre);
    }

    /// El índice abierto de `proyecto`, o `None` si hay que construirlo.
    fn abrir(&self, nombre: &str, proyecto: &Arc<Project>) -> Option<Arc<motor::Motor>> {
        {
            let mut abiertos = lock(&self.c.abiertos);
            if let Some(a) = abiertos.iter_mut().find(|a| a.nombre == nombre) {
                // Otro `Arc` es otro proyecto con el mismo nombre, o uno reabierto.
                if Arc::ptr_eq(a.motor.de(), proyecto) {
                    a.usado = Instant::now();
                    return Some(a.motor.clone());
                }
            }
        }
        let carpeta = fondo::carpeta_de(&self.c.carpeta, nombre)?;
        let motor = Arc::new(motor::abrir(&carpeta, proyecto)?);
        let mut abiertos = lock(&self.c.abiertos);
        let antes = abiertos.len();
        abiertos.retain(|a| a.nombre != nombre);
        while abiertos.len() >= ABIERTOS {
            let viejo = abiertos.iter().enumerate().min_by_key(|(_, a)| a.usado)?.0;
            abiertos.remove(viejo);
        }
        let solto = abiertos.len() < antes;
        abiertos.push(Abierto {
            nombre: nombre.to_string(),
            motor: motor.clone(),
            usado: Instant::now(),
        });
        drop(abiertos);
        if solto {
            find_index::return_freed_memory();
        }
        // El hilo de fondo cuenta desde ahora el tiempo sin uso.
        self.c.aviso.notify_all();
        Some(motor)
    }
}

impl Buscador for Indices {
    /// Solo lo apunta.
    fn cambio(&self, tronco: &Arc<Project>) {
        if tronco.trunk() == PRINCIPAL {
            self.apuntar(tronco);
        }
    }

    fn repasar(&self, troncos: &[Arc<Project>]) {
        let principales = || troncos.iter().filter(|t| t.trunk() == PRINCIPAL);
        let vivos: HashSet<&str> = principales().map(|t| t.base_name()).collect();
        let mut cola = lock(&self.c.cola);
        cola.vistos.retain(|n, _| vivos.contains(n.as_str()));
        let Cola {
            vistos,
            orden,
            pendientes,
            construidos,
            fallos,
            excedidos,
            danados,
            ..
        } = &mut *cola;
        orden.retain(|n| vistos.contains_key(n));
        pendientes.retain(|n, _| vistos.contains_key(n));
        construidos.retain(|n, _| vistos.contains_key(n));
        fallos.retain(|n, _| vistos.contains_key(n));
        excedidos.retain(|n| vistos.contains_key(n));
        danados.retain(|n| vistos.contains_key(n));
        lock(&self.c.bytes).retain(|n, _| vivos.contains(n.as_str()));
        for tronco in principales() {
            let nombre = tronco.base_name();
            ver(&self.c, &mut cola, nombre, motor::identidad(tronco));
            if cola.construidos.get(nombre) != Some(&tronco.tip().0) {
                apuntar(&self.c, &mut cola, tronco);
            }
        }
        cola.listado = true;
        if let Some((parar, nombre, de)) = &*lock(&self.c.actual)
            && cola.vistos.get(nombre) != Some(de)
        {
            parar.store(true, Ordering::SeqCst);
        }
        soltar_si(&self.c, |a| {
            cola.vistos.get(&a.nombre) != Some(&motor::identidad(a.motor.de()))
        });
        drop(cola);
        self.c.aviso.notify_all();
    }

    fn buscar(
        &self,
        tronco: &Arc<Project>,
        args: &Value,
        se_fue: &Leave,
    ) -> Result<Value, JigError> {
        let pedido = args::leer(args)?;
        let at = tronco.tx_id(pedido.at)?.0;
        if tronco.trunk() != PRINCIPAL {
            return Ok(vacia("unsupported", at));
        }
        let _hueco = self.hueco()?;
        if se_fue.left() {
            return Err(JigError::new(
                ErrorCode::Unavailable,
                msg!(es: "la búsqueda se abandonó", en: "the search was abandoned").get(),
            ));
        }
        let at32 = u32::try_from(at).map_err(|_| {
            JigError::internal(msg!(es: "la búsqueda falló", en: "the search failed").get())
        })?;
        let nombre = tronco.base_name().to_string();
        {
            let cola = lock(&self.c.cola);
            if cola.excedidos.contains(&nombre)
                && cola.vistos.get(&nombre) == Some(&motor::identidad(tronco))
            {
                return Ok(vacia("unsupported", at));
            }
        }
        let Some(abierto) = self.abrir(&nombre, tronco) else {
            self.apuntar(tronco);
            return Ok(vacia("building", at));
        };
        let retraso = at32.saturating_sub(abierto.indexado());
        if retraso > 0 {
            self.apuntar(tronco);
        }
        if retraso > RETRASO {
            return Ok(vacia("building", at));
        }
        let abandonar = || se_fue.left() || tronco.is_retired();
        let hecho = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            abierto.buscar(&pedido, at32, &abandonar)
        }))
        .map_err(|_| {
            self.soltar(&nombre);
            JigError::internal(msg!(es: "la búsqueda falló", en: "the search failed").get())
        })?;
        match hecho {
            Ok(respuesta) => Ok(respuesta),
            Err(motor::Fallo::Pedido) => Err(JigError::invalid(
                msg!(
                    es: "la expresión o un filtro de rutas no es válido",
                    en: "the expression or a path filter is not valid"
                )
                .get(),
            )),
            Err(fallo) => {
                if matches!(fallo, motor::Fallo::Danado) {
                    // Lo tira el hilo de fondo, que es el único que escribe ahí.
                    lock(&self.c.cola).danados.insert(nombre.clone());
                }
                self.soltar(&nombre);
                self.apuntar(tronco);
                Ok(vacia("building", at))
            }
        }
    }
}

impl Drop for Indices {
    fn drop(&mut self) {
        self.c.parar.store(true, Ordering::SeqCst);
        if let Some((parar, ..)) = &*lock(&self.c.actual) {
            parar.store(true, Ordering::SeqCst);
        }
        // Con el cerrojo tomado: el aviso no cae entre que el hilo mira `parar` y se duerme.
        drop(lock(&self.c.cola));
        self.c.aviso.notify_all();
        if let Some(hilo) = self.hilo.take() {
            let _ = hilo.join();
        }
    }
}

fn soltar_si(c: &Comun, sobra: impl Fn(&Abierto) -> bool) {
    let mut abiertos = lock(&c.abiertos);
    let antes = abiertos.len();
    abiertos.retain(|a| !sobra(a));
    let solto = abiertos.len() < antes;
    drop(abiertos);
    if solto {
        find_index::return_freed_memory();
    }
}

/// Apunta quién es el proyecto de `nombre`. Si era otro, se olvida todo lo suyo, su índice incluido.
fn ver(c: &Comun, cola: &mut Cola, nombre: &str, de: Identity) {
    let antes = cola.vistos.insert(nombre.to_string(), de.clone());
    if antes.is_none_or(|a| a == de) {
        return;
    }
    cola.construidos.remove(nombre);
    cola.fallos.remove(nombre);
    cola.excedidos.remove(nombre);
    cola.danados.remove(nombre);
    cola.sobran.insert(nombre.to_string());
    if let Some((parar, suyo, antiguo)) = &*lock(&c.actual)
        && suyo == nombre
        && *antiguo != de
    {
        parar.store(true, Ordering::SeqCst);
    }
}

fn apuntar(c: &Comun, cola: &mut Cola, tronco: &Arc<Project>) {
    // Un `Arc` de un proyecto borrado no puede pisar al que ya ocupa su nombre.
    if tronco.is_retired() {
        return;
    }
    let nombre = tronco.base_name();
    ver(c, cola, nombre, motor::identidad(tronco));
    if cola.excedidos.contains(nombre) {
        return;
    }
    cola.pendientes
        .insert(nombre.to_string(), Arc::downgrade(tronco));
    if !cola.orden.iter().any(|p| p == nombre) {
        cola.orden.push_back(nombre.to_string());
    }
}

fn vacia(estado: &str, at: u64) -> Value {
    json!({"state": estado, "at": at, "files": [], "cut": null, "next": null})
}

#[cfg(test)]
mod pruebas {
    use super::*;

    #[test]
    fn la_tercera_busqueda_a_la_vez_recibe_busy() {
        let home = tempfile::tempdir().unwrap();
        let work = tempfile::tempdir().unwrap();
        let ajustes = crate::Ajustes::new(home.path().into(), work.path().into());
        let server = crate::abrir(&ajustes).unwrap();
        let r = server.handle_value(json!({"id": "1", "op": "project_create",
            "args": {"project": "p", "files": [{"path": "a.txt", "content": "uno\n"}]}}));
        assert_eq!(r["ok"], true, "{r}");
        let indices = Indices::nuevo(home.path());
        let tronco = server.project("p").unwrap();
        let pedir = || indices.buscar(&tronco, &json!({"query": "uno"}), &Leave::default());
        let dos = (indices.hueco().unwrap(), indices.hueco().unwrap());
        assert_eq!(pedir().unwrap_err().code, ErrorCode::Busy);
        drop(dos);
        assert!(pedir().is_ok());
    }
}
