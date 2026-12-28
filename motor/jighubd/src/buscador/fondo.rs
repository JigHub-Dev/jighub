//! El hilo de fondo: construye de uno en uno, quita lo que sobra y suelta lo que nadie usa. Todo lo que escribe o
//! borra en `code-index` pasa aquí.

use std::collections::HashSet;
use std::fs;
use std::io::ErrorKind;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

use jig_server::Project;

use super::{Comun, SIN_USO, lock, motor, soltar_si};

const PRIMERA_ESPERA: Duration = Duration::from_secs(1);
const ESPERA_MAXIMA: Duration = Duration::from_secs(3600);
const DISCO_LIBRE: u64 = 2 << 30;
/// Un índice pasa de la raya si ocupa más que esto y que el doble del texto de la punta. Medido: de 10 % a 40 % de
/// ese texto con toda la historia.
const SIEMPRE_CABE: u64 = 256 << 20;

enum Tarea {
    Limpiar,
    Construir(String, Arc<Project>),
    Soltar,
}

pub(super) fn correr(c: &Comun) {
    find_index::low::lower_priority();
    while let Some(tarea) = esperar(c) {
        let bien = catch_unwind(AssertUnwindSafe(|| match &tarea {
            Tarea::Limpiar => limpiar(c),
            Tarea::Construir(nombre, tronco) => construir(c, nombre, tronco),
            Tarea::Soltar => soltar(c),
        }))
        .is_ok();
        *lock(&c.actual) = None;
        if let Tarea::Construir(nombre, tronco) = &tarea
            && !bien
        {
            fallo(c, nombre, tronco);
        }
        lock(&c.cola).trabajando = false;
    }
}

fn esperar(c: &Comun) -> Option<Tarea> {
    let mut cola = lock(&c.cola);
    loop {
        if c.parar.load(Ordering::SeqCst) {
            return None;
        }
        let ahora = Instant::now();
        let caduca = lock(&c.abiertos).iter().map(|a| a.usado + SIN_USO).min();
        if caduca.is_some_and(|t| t <= ahora) {
            cola.trabajando = true;
            return Some(Tarea::Soltar);
        }
        if cola.listado || !cola.sobran.is_empty() {
            cola.trabajando = true;
            return Some(Tarea::Limpiar);
        }
        let listo = cola
            .orden
            .iter()
            .position(|p| cola.fallos.get(p).is_none_or(|(_, t)| *t <= ahora));
        if let Some(nombre) = listo.and_then(|i| cola.orden.remove(i)) {
            // Si ya no está, se borró.
            if let Some(tronco) = cola.pendientes.remove(&nombre).and_then(|t| t.upgrade()) {
                cola.trabajando = true;
                return Some(Tarea::Construir(nombre, tronco));
            }
            continue;
        }
        let reintento = cola
            .orden
            .iter()
            .filter_map(|p| cola.fallos.get(p).map(|f| f.1))
            .min();
        cola = match caduca.into_iter().chain(reintento).min() {
            Some(t) => {
                c.aviso
                    .wait_timeout(cola, t.saturating_duration_since(ahora))
                    .unwrap_or_else(|e| e.into_inner())
                    .0
            }
            None => c.aviso.wait(cola).unwrap_or_else(|e| e.into_inner()),
        };
    }
}

fn soltar(c: &Comun) {
    soltar_si(c, |a| a.usado.elapsed() >= SIN_USO);
}

fn fallo(c: &Comun, nombre: &str, tronco: &Arc<Project>) {
    lock(&c.cuentas).fallidas += 1;
    let mut cola = lock(&c.cola);
    let veces = cola.fallos.get(nombre).map_or(0, |f| f.0);
    let espera = PRIMERA_ESPERA
        .saturating_mul(1 << veces.min(16))
        .min(ESPERA_MAXIMA);
    cola.fallos
        .insert(nombre.to_string(), (veces + 1, Instant::now() + espera));
    super::apuntar(c, &mut cola, tronco);
}

/// `code-index` tiene que ser una carpeta de verdad: con un enlace, lo que se borrara quedaría fuera.
fn carpeta_propia(raiz: &Path) -> bool {
    match fs::symlink_metadata(raiz) {
        Ok(m) => m.is_dir(),
        Err(e) => e.kind() == ErrorKind::NotFound,
    }
}

/// La carpeta del índice de `nombre`, o `None` si el nombre o lo que hay en el disco no dejan usarla.
pub(super) fn carpeta_de(raiz: &Path, nombre: &str) -> Option<PathBuf> {
    jig_store::validate_name(nombre).ok()?;
    let dir = raiz.join(nombre);
    let enlace = fs::symlink_metadata(&dir).is_ok_and(|m| !m.is_dir());
    (carpeta_propia(raiz) && !enlace).then_some(dir)
}

/// Quita una entrada de `code-index` sin seguir enlaces.
fn quitar(entrada: &Path) {
    let Ok(m) = fs::symlink_metadata(entrada) else {
        return;
    };
    // Si no se puede, se vuelve a intentar en el siguiente repaso.
    let _ = if m.is_dir() {
        fs::remove_dir_all(entrada)
    } else {
        fs::remove_file(entrada)
    };
}

fn limpiar(c: &Comun) {
    let (vivos, sobran) = {
        let mut cola = lock(&c.cola);
        let vivos: Option<HashSet<String>> =
            std::mem::take(&mut cola.listado).then(|| cola.vistos.keys().cloned().collect());
        (vivos, std::mem::take(&mut cola.sobran))
    };
    if !carpeta_propia(&c.carpeta) {
        return;
    }
    let Ok(entradas) = fs::read_dir(&c.carpeta) else {
        return;
    };
    for entrada in entradas.flatten() {
        let nombre = entrada.file_name();
        let sobra = nombre.to_str().is_some_and(|n| sobran.contains(n))
            || vivos
                .as_ref()
                .is_some_and(|v| nombre.to_str().is_none_or(|n| !v.contains(n)));
        if sobra {
            quitar(&entrada.path());
            if let Some(n) = nombre.to_str() {
                lock(&c.bytes).remove(n);
            }
        }
    }
}

fn construir(c: &Comun, nombre: &str, proyecto: &Arc<Project>) {
    let de = motor::identidad(proyecto);
    // Mientras esperaba su turno pudo borrarse, o ser ya otro con su nombre.
    let vigente = || !proyecto.is_retired() && lock(&c.cola).vistos.get(nombre) == Some(&de);
    let parar = Arc::new(AtomicBool::new(false));
    *lock(&c.actual) = Some((parar.clone(), nombre.to_string(), de.clone()));
    // Después de publicar `actual`: un apagado o un borrado anterior no se pierde.
    if c.parar.load(Ordering::SeqCst) || !vigente() {
        return;
    }
    // Un enlace o un archivo donde va la carpeta del índice se quita, sin seguirlo.
    let ahi = c.carpeta.join(nombre);
    if carpeta_propia(&c.carpeta) && fs::symlink_metadata(&ahi).is_ok_and(|m| !m.is_dir()) {
        quitar(&ahi);
    }
    let Some(dir) = carpeta_de(&c.carpeta, nombre) else {
        return fallo(c, nombre, proyecto);
    };
    if fs::create_dir_all(&dir).is_err()
        || find_index::low::free_bytes(&dir).is_some_and(|libre| libre < DISCO_LIBRE)
    {
        return fallo(c, nombre, proyecto);
    }
    if lock(&c.cola).danados.remove(nombre) && find_index::Shelf::discard(&dir).is_err() {
        lock(&c.cola).danados.insert(nombre.to_string());
        return fallo(c, nombre, proyecto);
    }
    let punta = proyecto.tip().0;
    let inicio = Instant::now();
    let hecho = motor::actualizar(&dir, proyecto, &parar);
    if parar.load(Ordering::SeqCst) {
        return;
    }
    let Ok(hecho) = hecho else {
        return fallo(c, nombre, proyecto);
    };
    if let Some(motivo) = hecho.sin_definiciones
        && !c.avisado.swap(true, Ordering::SeqCst)
    {
        eprintln!(
            "jighubd: no se pueden sacar definiciones ({motivo}); el texto se indexa y se busca igual"
        );
    }
    let ms = inicio.elapsed().as_millis() as u64;
    let ocupa: u64 = fs::read_dir(&dir).map_or(0, |d| {
        d.flatten()
            .filter_map(|e| e.metadata().ok())
            .map(|m| m.len())
            .sum()
    });
    let excede = ocupa > SIEMPRE_CABE.max(hecho.texto.saturating_mul(2));
    {
        let mut cuentas = lock(&c.cuentas);
        cuentas.construcciones += 1;
        cuentas.excedidas += u64::from(excede);
        cuentas.ultima_ms = ms;
        cuentas.total_ms += ms;
    }
    // Lo abierto es de antes: la siguiente búsqueda abre lo nuevo, con los paquetes de ahora.
    soltar_si(c, |a| a.nombre == nombre);
    let mut cola = lock(&c.cola);
    cola.fallos.remove(nombre);
    cola.construidos.insert(nombre.to_string(), punta);
    if excede {
        cola.excedidos.insert(nombre.to_string());
        cola.orden.retain(|p| p != nombre);
        drop(cola);
        quitar(&dir);
        lock(&c.bytes).remove(nombre);
    } else {
        drop(cola);
        lock(&c.bytes).insert(nombre.to_string(), ocupa);
    }
    find_index::return_freed_memory();
}
