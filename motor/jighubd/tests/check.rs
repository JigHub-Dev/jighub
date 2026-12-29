//! `jighubd --check`: un hogar sano sale 0, lo dañado y lo que falta se nombra y sale 1, y en ningún caso cambia el hogar.

mod comun;

use std::collections::{BTreeMap, HashMap};
use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use comun::{Casa, local};
use jig_store::{BlobStore, DEFAULT_MAX_DEPTH, RepackOptions};
use jig_types::Hash;
use serde_json::json;

const SUELTO: &str = "suelto 4f9a1c7e2b\n";
const EMPAQUETADO: &str = "empaquetado 8d03b6e5a1\n";
const BORRADO: &str = "borrado 2c6e90af41\n";

fn foto(dir: &Path, salida: &mut BTreeMap<PathBuf, (u32, Vec<u8>)>) {
    for entrada in fs::read_dir(dir).unwrap() {
        let ruta = entrada.unwrap().path();
        let datos = fs::symlink_metadata(&ruta).unwrap();
        let modo = datos.permissions().mode();
        if datos.is_dir() {
            salida.insert(ruta.clone(), (modo, Vec::new()));
            foto(&ruta, salida);
        } else if datos.is_file() {
            salida.insert(ruta.clone(), (modo, fs::read(&ruta).unwrap()));
        }
    }
}

fn check(home: &Path, proyectos: &[&str]) -> (i32, String) {
    let r = Command::new(env!("CARGO_BIN_EXE_jighubd"))
        .arg("--home")
        .arg(home)
        .arg("--check")
        .args(proyectos)
        .output()
        .unwrap();
    (
        r.status.code().unwrap(),
        String::from_utf8_lossy(&r.stdout).into_owned(),
    )
}

fn cambiar_un_bit(ruta: &Path, posicion: usize) {
    let modo = fs::metadata(ruta).unwrap().permissions();
    fs::set_permissions(ruta, fs::Permissions::from_mode(0o644)).unwrap();
    let mut datos = fs::read(ruta).unwrap();
    datos[posicion] ^= 1;
    fs::write(ruta, datos).unwrap();
    fs::set_permissions(ruta, modo).unwrap();
}

#[test]
fn nombra_lo_danado_y_lo_que_falta_sin_tocar_el_hogar() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    local(
        &server,
        "project_create",
        json!({"project": "demo", "files": [
            {"path": "suelto.txt", "content": SUELTO},
            {"path": "paquete.txt", "content": EMPAQUETADO},
            {"path": "borrado.txt", "content": BORRADO},
        ]}),
    );
    let home = casa.home.path();
    let blobs = home.join("projects/demo/blobs");
    let suelto = Hash::of(SUELTO.as_bytes());
    let empaquetado = Hash::of(EMPAQUETADO.as_bytes());
    let borrado = Hash::of(BORRADO.as_bytes());
    let almacen = BlobStore::open(&blobs).unwrap();
    almacen
        .repack(&RepackOptions {
            grace: Duration::ZERO,
            max_depth: DEFAULT_MAX_DEPTH,
            is_live: &|_| true,
            keep_loose: &|h| *h == suelto || *h == borrado,
            hints: &HashMap::new(),
            dry_run: false,
            max_loose_bytes: None,
            keep_old_packs: false,
            cache_bytes: 1 << 20,
            pause: &|| {},
        })
        .unwrap();
    server.flush_activity();

    // Con el servidor abierto.
    let (sale, texto) = check(home, &[]);
    assert_eq!(sale, 0, "{texto}");
    assert!(texto.contains("demo: bien, "), "{texto}");
    assert_eq!(check(home, &["no-esta"]).0, 2);

    fs::remove_file(almacen.get_path(&borrado)).unwrap();
    let (sale, texto) = check(home, &[]);
    assert_eq!(sale, 1, "{texto}");
    assert!(texto.contains("demo: FALTAN 1 de "), "{texto}");
    assert!(
        texto.contains(&format!("{borrado}  borrado.txt @1")),
        "{texto}"
    );
    assert!(!texto.contains("DAÑADO"), "{texto}");

    cambiar_un_bit(&almacen.get_path(&suelto), 0);
    let paquete = fs::read_dir(blobs.join("packs"))
        .unwrap()
        .map(|e| e.unwrap().path())
        .find(|p| p.extension().is_some_and(|e| e == "pack"))
        .unwrap();
    let datos = fs::read(&paquete).unwrap();
    let donde = datos
        .windows(EMPAQUETADO.len())
        .position(|w| w == EMPAQUETADO.as_bytes())
        .unwrap();
    cambiar_un_bit(&paquete, donde);

    let mut antes = BTreeMap::new();
    foto(home, &mut antes);
    let (sale, texto) = check(home, &["demo"]);
    assert_eq!(sale, 1, "{texto}");
    assert!(texto.contains("demo: DAÑADO, 2 de "), "{texto}");
    assert!(texto.contains("demo: FALTAN 1 de "), "{texto}");
    for (huella, ruta) in [(suelto, "suelto.txt @1"), (empaquetado, "paquete.txt @1")] {
        assert!(texto.contains(&format!("{huella}  {ruta}")), "{texto}");
    }
    let mut despues = BTreeMap::new();
    foto(home, &mut despues);
    assert!(antes == despues, "el hogar cambió");
}
