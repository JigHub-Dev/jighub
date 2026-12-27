//! `jighubd --home <hogar> --check [proyecto…]`: lee todo lo guardado, lo compara con su huella y mira que esté todo lo
//! que nombra la historia.
//!
//! No escribe en el hogar ni toma el cerrojo, así que se puede correr con el servidor en marcha: no abre los proyectos
//! como él (que al abrir recupera y escribe), y el almacén de contenidos lo abre sobre una sombra de enlaces en la
//! carpeta temporal, porque abrirlo crea lo que le falte. Lo que desaparece mientras se mira se recogió o se empaquetó.
//! Qué está se sabe por los registros: cada uno nombra su manifiesto, sus notas y lo que cambia respecto al anterior,
//! así que entre todos nombran el contenido de todos los manifiestos sin volver a abrirlos. jig no borra nada de la
//! historia (`gc` lo conserva, una copia con corte lleva entero lo que copia y las notas que no viajan no se nombran).

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::fs::{self, File};
use std::io::{self, BufReader, Read};
use std::os::unix::fs::{DirBuilderExt, FileExt, symlink};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::sync::atomic::{AtomicU64, AtomicUsize, Ordering};
use std::time::Duration;

use jig_store::{BlobStore, PackCheck, ProjectInfo, TRUNKS_DIR};
use jig_types::{ChangeOp, EntryKind, Hash, TxId, TxRecord};

/// Los que leen sueltos; con el de los paquetes, tres en total.
const HILOS: usize = 2;
const EN_LISTA: usize = 50;
/// El formato del registro (`log/trunk.log`): jig no publica cómo leerlo sin abrirlo para escribir.
const MARCA: &[u8; 8] = b"JIGLOG\0\0";
const CABECERA: u64 = 12;
const REGISTRO_MAX: u64 = 256 << 20;

#[derive(Default)]
struct Informe {
    contenidos: u64,
    /// Contenidos y manifiestos que no son lo que su huella dice.
    rotos: BTreeMap<Hash, String>,
    /// Daño que no es de un contenido concreto: un registro, un índice, un paquete.
    otros: Vec<String>,
    /// El archivo de un paquete no es el de su índice: solo cuenta si no señala ya a un contenido.
    paquetes: Vec<String>,
    /// Cuántas huellas distintas nombra la historia, y cuáles no están ni sueltas ni empaquetadas.
    nombrados: u64,
    faltan: BTreeSet<Hash>,
    sin_mirar: Vec<String>,
}

impl Informe {
    fn danados(&self) -> u64 {
        let paquetes = if self.rotos.is_empty() {
            self.paquetes.len()
        } else {
            0
        };
        (self.rotos.len() + self.otros.len() + paquetes) as u64
    }

    /// Un fallo al leer `que`: sin permiso no se sabe nada; cualquier otro es del disco.
    fn fallo(&mut self, que: &Path, e: &io::Error) {
        let texto = format!("{}: {e}", que.display());
        if e.kind() == io::ErrorKind::PermissionDenied {
            self.sin_mirar.push(texto);
        } else {
            self.otros.push(texto);
        }
    }

    /// Las entradas de `dir`; que no exista no es un fallo.
    fn entradas(&mut self, dir: &Path) -> Vec<(String, PathBuf)> {
        let leidas = fs::read_dir(dir).and_then(|rd| {
            rd.map(|e| e.map(|e| (e.file_name().to_string_lossy().into_owned(), e.path())))
                .collect::<io::Result<Vec<_>>>()
        });
        match leidas {
            Ok(mut v) => {
                v.sort();
                v
            }
            Err(e) if e.kind() == io::ErrorKind::NotFound => Vec::new(),
            Err(e) => {
                self.fallo(dir, &e);
                Vec::new()
            }
        }
    }

    /// Los archivos `ab/<resto>` bajo `dir`, con la huella que su nombre promete.
    fn por_huella(&mut self, dir: &Path) -> Vec<(Hash, PathBuf)> {
        let mut salida = Vec::new();
        for (prefijo, carpeta) in self.entradas(dir) {
            if prefijo.len() != 2 || !prefijo.bytes().all(|b| b.is_ascii_hexdigit()) {
                continue;
            }
            for (resto, ruta) in self.entradas(&carpeta) {
                if let Ok(huella) = Hash::from_hex(&format!("{prefijo}{resto}")) {
                    salida.push((huella, ruta));
                }
            }
        }
        salida
    }
}

/// `blobs/` visto a través de enlaces, para que abrirlo no escriba en el hogar. Se borra al soltarlo.
struct Sombra {
    dir: PathBuf,
    blobs: BlobStore,
}

impl Sombra {
    fn abrir(real: &Path) -> Result<Sombra, String> {
        static N: AtomicU64 = AtomicU64::new(0);
        let dir = std::env::temp_dir().join(format!(
            "jighubd-check-{}-{}",
            std::process::id(),
            N.fetch_add(1, Ordering::Relaxed)
        ));
        let armar = || -> Result<BlobStore, String> {
            let real = std::path::absolute(real).map_err(|e| e.to_string())?;
            let blobs = dir.join("blobs");
            fs::DirBuilder::new()
                .recursive(true)
                .mode(0o700)
                .create(&blobs)
                .map_err(|e| format!("{}: {e}", blobs.display()))?;
            for entrada in fs::read_dir(&real).map_err(|e| format!("{}: {e}", real.display()))? {
                let nombre = entrada.map_err(|e| e.to_string())?.file_name();
                if !nombre.to_string_lossy().starts_with('.') {
                    symlink(real.join(&nombre), blobs.join(&nombre)).map_err(|e| e.to_string())?;
                }
            }
            BlobStore::open(&blobs).map_err(|e| e.message)
        };
        match armar() {
            Ok(blobs) => Ok(Sombra { dir, blobs }),
            Err(e) => {
                let _ = fs::remove_dir_all(&dir);
                Err(e)
            }
        }
    }
}

impl Drop for Sombra {
    fn drop(&mut self) {
        // No sigue los enlaces.
        let _ = fs::remove_dir_all(&self.dir);
    }
}

enum Trama {
    Entera(Vec<u8>, u64),
    /// Cortada: lo normal al final mientras se está escribiendo.
    Cortada,
    Mala,
}

fn trama(r: &mut impl Read, pos: u64, largo: u64) -> io::Result<Trama> {
    if largo - pos < 8 {
        return Ok(Trama::Cortada);
    }
    let mut cabeza = [0u8; 8];
    r.read_exact(&mut cabeza)?;
    let n = u64::from(u32::from_le_bytes(std::array::from_fn(|i| cabeza[i])));
    let crc = u32::from_le_bytes(std::array::from_fn(|i| cabeza[4 + i]));
    if n == 0 || n > REGISTRO_MAX || n > largo - pos - 8 {
        return Ok(Trama::Cortada);
    }
    let mut datos = vec![0u8; n as usize];
    r.read_exact(&mut datos)?;
    Ok(if crc32fast::hash(&datos) == crc {
        Trama::Entera(datos, pos + 8 + n)
    } else {
        Trama::Mala
    })
}

/// Si en algún punto de `resto` empieza un registro entero y bueno: lo de antes está dañado, no a medio escribir.
fn hay_registro(resto: &[u8]) -> bool {
    (0..resto.len().saturating_sub(8)).any(|i| {
        resto[i + 8] == b'{'
            && matches!(
                trama(&mut &resto[i..], i as u64, resto.len() as u64),
                Ok(Trama::Entera(d, _)) if serde_json::from_slice::<TxRecord>(&d).is_ok()
            )
    })
}

/// Recorre un registro sin su cerrojo y de uno en uno.
fn registro(ruta: &Path, mut cada: impl FnMut(TxRecord)) -> io::Result<()> {
    let mal = |texto: String| io::Error::new(io::ErrorKind::InvalidData, texto);
    let archivo = File::open(ruta)?;
    let largo = archivo.metadata()?.len();
    let mut lector = BufReader::with_capacity(1 << 20, &archivo);
    let mut cabecera = [0u8; CABECERA as usize];
    lector.read_exact(&mut cabecera)?;
    if &cabecera[..8] != MARCA || cabecera[8..] != 1u32.to_le_bytes() {
        return Err(mal("la cabecera no es la de un registro".into()));
    }
    let (mut pos, mut n) = (CABECERA, 0u64);
    while pos < largo {
        match trama(&mut lector, pos, largo)? {
            Trama::Entera(datos, sigue) => {
                let tx: TxRecord = serde_json::from_slice(&datos)
                    .map_err(|e| mal(format!("el registro @{} no se entiende: {e}", n + 1)))?;
                if tx.id != TxId(n + 1) || tx.parent != TxId(n) {
                    return Err(mal(format!("después de @{n} viene {}", tx.id)));
                }
                cada(tx);
                (pos, n) = (sigue, n + 1);
            }
            fin => {
                let mut resto = vec![0u8; (largo - pos - 1) as usize];
                archivo.read_exact_at(&mut resto, pos + 1)?;
                // Una trama entera con otra suma puede estar escribiéndose: se mira otra vez.
                let sigue_mala = matches!(fin, Trama::Mala) && {
                    std::thread::sleep(Duration::from_millis(300));
                    let mut otra = vec![0u8; (largo - pos) as usize];
                    archivo.read_exact_at(&mut otra, pos)?;
                    matches!(trama(&mut &otra[..], pos, largo)?, Trama::Mala)
                };
                if sigue_mala || hay_registro(&resto) {
                    return Err(mal(format!("dañado después de @{n}")));
                }
                break;
            }
        }
    }
    Ok(())
}

/// Los registros del proyecto: el del tronco principal y los de los demás.
fn registros(informe: &mut Informe, proyecto: &Path) -> Vec<(String, PathBuf)> {
    let mut salida = vec![(String::new(), proyecto.join("log").join("trunk.log"))];
    for (nombre, carpeta) in informe.entradas(&proyecto.join(TRUNKS_DIR)) {
        if !nombre.starts_with('.') && carpeta.is_dir() {
            salida.push((
                format!("{nombre}:"),
                carpeta.join("log").join("trunk.log"),
            ));
        }
    }
    salida
}

fn huella_de(ruta: &Path) -> io::Result<Hash> {
    let mut suma = blake3::Hasher::new();
    suma.update_reader(File::open(ruta)?)?;
    Ok(Hash(*suma.finalize().as_bytes()))
}

/// Los sueltos que no dan su huella, leídos a trozos en [`HILOS`] hilos.
fn sueltos_malos(sueltos: &[(Hash, PathBuf)]) -> Vec<(Hash, PathBuf, Option<io::Error>)> {
    let siguiente = AtomicUsize::new(0);
    std::thread::scope(|s| {
        let hilos: Vec<_> = (0..HILOS)
            .map(|_| {
                s.spawn(|| {
                    let mut malos = Vec::new();
                    while let Some((huella, ruta)) =
                        sueltos.get(siguiente.fetch_add(1, Ordering::Relaxed))
                    {
                        match huella_de(ruta) {
                            Ok(h) if h == *huella => {}
                            Ok(_) => malos.push((*huella, ruta.clone(), None)),
                            Err(e) if e.kind() == io::ErrorKind::NotFound => {}
                            Err(e) => malos.push((*huella, ruta.clone(), Some(e))),
                        }
                    }
                    malos
                })
            })
            .collect();
        hilos
            .into_iter()
            .flat_map(|h| h.join().unwrap_or_else(|e| std::panic::resume_unwind(e)))
            .collect()
    })
}

/// Lo que un registro nombra, y dónde.
fn nombra(tx: &TxRecord, mut cada: impl FnMut(Hash, Uso<'_>)) {
    cada(tx.manifest, Uso::Manifiesto);
    if let Some(notas) = tx.dossier.notes {
        cada(notas, Uso::Notas);
    }
    for cambio in &tx.changes {
        let entradas = match &cambio.op {
            ChangeOp::Add(e) | ChangeOp::Delete(e) => [Some(e), None],
            ChangeOp::Modify { from, to } => [Some(to), Some(from)],
        };
        for e in entradas.into_iter().flatten() {
            if !matches!(e.kind, EntryKind::Dir) {
                cada(e.hash, Uso::Ruta(cambio.path.as_str()));
            }
        }
    }
}

enum Uso<'a> {
    Manifiesto,
    Notas,
    Ruta(&'a str),
}

fn contenidos(
    informe: &mut Informe,
    real: &Path,
    orden: &[Hash],
    nombrados: &HashSet<Hash>,
) -> Result<(), String> {
    let sombra = Sombra::abrir(real)?;

    // Sin permiso, jig se salta el paquete o lo da por dañado.
    let mut legibles = true;
    for (_, ruta) in informe.entradas(&real.join("packs")) {
        if let Err(e) = File::open(&ruta)
            && e.kind() == io::ErrorKind::PermissionDenied
        {
            informe.fallo(&ruta, &e);
            legibles = false;
        }
    }
    // Los paquetes, que son lo más largo, a la vez que lo suelto y los manifiestos.
    let paquetes = std::thread::scope(|s| {
        let hilo = legibles.then(|| s.spawn(|| sombra.blobs.verify_packs()));
        sin_empaquetar(informe, &sombra, real, orden)?;
        Ok::<_, String>(
            hilo.map(|h| h.join().unwrap_or_else(|e| std::panic::resume_unwind(e))),
        )
    })?;
    let Some(paquetes) = paquetes else {
        return Ok(());
    };
    de_los_paquetes(informe, real, paquetes)?;

    let ausentes: Vec<&Hash> = nombrados
        .iter()
        .filter(|h| !informe.rotos.contains_key(h) && !sombra.blobs.contains(h))
        .collect();
    if !ausentes.is_empty() {
        // Otra mirada: pudo pasar a un paquete desde que se abrió.
        let ahora = Sombra::abrir(real)?;
        informe.faltan = ausentes
            .into_iter()
            .filter(|h| !ahora.blobs.contains(h))
            .copied()
            .collect();
    }
    Ok(())
}

/// Los contenidos sueltos y las fichas sueltas de los manifiestos.
fn sin_empaquetar(
    informe: &mut Informe,
    sombra: &Sombra,
    real: &Path,
    orden: &[Hash],
) -> Result<(), String> {
    let sueltos = informe.por_huella(real);
    informe.contenidos += sueltos.len() as u64;
    for (huella, ruta, error) in sueltos_malos(&sueltos) {
        // La copia suelta de uno empaquetado es una caché: si el paquete lo da bien, no se ha perdido.
        if !ruta.exists() || Sombra::abrir(real)?.blobs.read(&huella).is_ok() {
            continue;
        }
        match error {
            Some(e) if e.kind() == io::ErrorKind::PermissionDenied => informe.fallo(&ruta, &e),
            Some(e) => {
                informe.rotos.insert(huella, e.to_string());
            }
            None => {
                informe.rotos.insert(huella, "suelto".into());
            }
        }
    }

    // En el orden de la historia, cada manifiesto encuentra hecho el árbol en que se apoya.
    let puesto: HashMap<&Hash, usize> = orden.iter().enumerate().map(|(i, h)| (h, i)).collect();
    let mut fichas = informe.por_huella(&real.join("manifests"));
    fichas.sort_by_key(|(h, _)| puesto.get(h).copied().unwrap_or(usize::MAX));
    informe.contenidos += fichas.len() as u64;
    for (huella, ruta) in fichas {
        if sombra.blobs.read(&huella).is_ok() || !ruta.exists() {
            continue;
        }
        if let Err(e) = Sombra::abrir(real)?.blobs.read(&huella)
            && ruta.exists()
        {
            informe.rotos.insert(huella, e.message);
        }
    }

    Ok(())
}

fn de_los_paquetes(informe: &mut Informe, real: &Path, leidos: PackCheck) -> Result<(), String> {
    let PackCheck {
        objects,
        mut problems,
        ..
    } = leidos;
    informe.contenidos += objects;
    if !problems.is_empty() {
        // Otra mirada: una recogida pudo cambiar los paquetes a media lectura.
        let otra: HashSet<String> = Sombra::abrir(real)?
            .blobs
            .verify_packs()
            .problems
            .into_iter()
            .collect();
        problems.retain(|p| otra.contains(p));
    }
    for p in problems {
        let (quien, que) = p.split_once(": ").unwrap_or((p.as_str(), ""));
        match Hash::from_hex(quien) {
            Ok(huella) => {
                informe.rotos.insert(huella, que.to_string());
            }
            Err(_) if que == "the file does not match its index" => informe.paquetes.push(p),
            Err(_) => informe.otros.push(format!("paquete {p}")),
        }
    }
    Ok(())
}

/// Dónde se usa primero cada contenido de `buscados`.
fn usos(registros: &[(String, PathBuf)], buscados: &HashSet<Hash>) -> HashMap<Hash, String> {
    let mut salida = HashMap::new();
    for (tronco, ruta) in registros {
        // Un registro dañado ya está en el informe: vale lo que se lea de él.
        let _ = registro(ruta, |tx| {
            nombra(&tx, |huella, uso| {
                if buscados.contains(&huella) {
                    salida.entry(huella).or_insert_with(|| match uso {
                        Uso::Manifiesto => format!("manifiesto de {tronco}{}", tx.id),
                        Uso::Notas => format!("notas de {tronco}{}", tx.id),
                        Uso::Ruta(r) => format!("{r} {tronco}{}", tx.id),
                    });
                }
            });
        });
    }
    salida
}

fn mirar(proyecto: &Path) -> (Informe, HashMap<Hash, String>) {
    let mut informe = Informe::default();
    let ficha = proyecto.join("project.json");
    match fs::read(&ficha) {
        Ok(datos) => {
            if let Err(e) = serde_json::from_slice::<ProjectInfo>(&datos) {
                informe.otros.push(format!("project.json: {e}"));
            }
        }
        Err(e) => informe.fallo(&ficha, &e),
    }
    let registros = registros(&mut informe, proyecto);
    let mut orden = Vec::new();
    let mut nombrados = HashSet::new();
    for (_, ruta) in &registros {
        let leido = registro(ruta, |tx| {
            orden.push(tx.manifest);
            nombra(&tx, |huella, _| {
                nombrados.insert(huella);
            });
        });
        if let Err(e) = leido {
            informe.fallo(ruta, &e);
        }
    }
    let blobs = proyecto.join("blobs");
    if !blobs.is_dir() {
        informe.otros.push(format!("{}: no está", blobs.display()));
    } else if let Err(e) = contenidos(&mut informe, &blobs, &orden, &nombrados) {
        informe.sin_mirar.push(e);
    }
    informe.nombrados = nombrados.len() as u64;
    let buscados: HashSet<Hash> = informe
        .rotos
        .keys()
        .take(EN_LISTA)
        .chain(informe.faltan.iter().take(EN_LISTA))
        .copied()
        .collect();
    let usos = if buscados.is_empty() {
        HashMap::new()
    } else {
        usos(&registros, &buscados)
    };
    (informe, usos)
}

/// 95476 se escribe 95.476.
fn cifra(n: u64) -> String {
    let t = n.to_string();
    let mut salida = String::new();
    for (i, c) in t.chars().enumerate() {
        if i > 0 && (t.len() - i).is_multiple_of(3) {
            salida.push('.');
        }
        salida.push(c);
    }
    salida
}

/// Sale con 0 si todo está bien, 1 si hay daño o falta algo y 2 si algo no se pudo comprobar.
pub fn check(home: &Path, pedidos: &[String]) -> ExitCode {
    let todos = home
        .join("projects")
        .is_dir()
        .then(|| jig_store::list_projects(home));
    let todos = match todos {
        Some(Ok(v)) => v,
        Some(Err(e)) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(2);
        }
        None => {
            eprintln!("jighubd: {} no es un hogar: no tiene projects/", home.display());
            return ExitCode::from(2);
        }
    };
    let mut faltan = 0u64;
    for p in pedidos.iter().filter(|p| !todos.contains(p)) {
        println!("{p}: sin comprobar: no hay ningún proyecto con ese nombre");
        faltan += 1;
    }
    let (mut proyectos, mut total, mut danados, mut perdidos) = (0u64, 0u64, 0u64, 0u64);
    for nombre in todos
        .iter()
        .filter(|n| pedidos.is_empty() || pedidos.contains(n))
    {
        let dir = jig_store::project_dir(home, nombre);
        let (informe, usos) = mirar(&dir);
        if !dir.join("project.json").exists() {
            continue; // Se borró mientras se miraba.
        }
        proyectos += 1;
        total += informe.contenidos;
        let rotos = informe.danados();
        danados += rotos;
        if rotos > 0 {
            println!(
                "{nombre}: DAÑADO, {} de {}",
                cifra(rotos),
                cifra(informe.contenidos.max(rotos))
            );
            let lineas = informe
                .rotos
                .iter()
                .map(|(h, que)| match usos.get(h) {
                    Some(uso) => format!("{h}  {uso}  ({que})"),
                    None => format!("{h}  ({que})"),
                })
                .chain(informe.paquetes.iter().map(|p| format!("paquete {p}")))
                .chain(informe.otros.iter().cloned());
            for linea in lineas.take(EN_LISTA) {
                println!("  {linea}");
            }
        }
        let ausentes = informe.faltan.len() as u64;
        perdidos += ausentes;
        if ausentes > 0 {
            println!(
                "{nombre}: FALTAN {} de {}",
                cifra(ausentes),
                cifra(informe.nombrados)
            );
            for h in informe.faltan.iter().take(EN_LISTA) {
                match usos.get(h) {
                    Some(uso) => println!("  {h}  {uso}"),
                    None => println!("  {h}"),
                }
            }
        }
        if !informe.sin_mirar.is_empty() {
            faltan += 1;
            println!("{nombre}: sin comprobar: {}", informe.sin_mirar.join("; "));
        } else if rotos == 0 && ausentes == 0 {
            println!("{nombre}: bien, {} contenidos", cifra(informe.contenidos));
        }
    }
    println!(
        "Total: {} proyectos, {} contenidos, {} dañados, {} faltan, {} sin comprobar",
        cifra(proyectos),
        cifra(total),
        cifra(danados),
        cifra(perdidos),
        cifra(faltan)
    );
    ExitCode::from(if danados > 0 || perdidos > 0 {
        1
    } else if faltan > 0 {
        2
    } else {
        0
    })
}
