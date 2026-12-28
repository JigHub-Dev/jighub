//! `jighubd` no crea carpetas de trabajo ni lanza nada de un proyecto, diga lo que diga `jigd.toml` y el `jig.toml`
//! de dentro. `git` (espejo) y `df` (`health`) son del motor y quedan fuera.

use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use jig_server::OPERATIONS;
use jighubd::{Ajustes, Server, abrir};
use serde_json::{Value, json};

fn call(server: &Arc<Server>, id: usize, op: &str, args: Value) -> Value {
    server.handle_value(json!({"id": format!("solo-{id}"), "op": op, "args": args}))
}

/// Cada orden del proyecto apunta su nombre en `testigo`.
fn jig_toml(testigo: &Path) -> String {
    let w = testigo.display();
    format!(
        r#"[commands]
check = "echo check >> {w}"
relocate = "echo relocate >> {w}"
setup = "echo setup >> {w}"

[resolver]
enabled = true
command = "echo resolver >> {w}"
sandbox = false

[verify]
enabled = true
mode = "idle"
idle_load_below = 1000.0
busy_when = "echo busy_when >> {w}; false"
command = "echo verify >> {w}"
"#
    )
}

/// Archivos, y cualquier cosa con pinta de carpeta de trabajo del proyecto, bajo `dir`.
fn hecho_en(dir: &Path) -> Vec<String> {
    let mut hallado = Vec::new();
    for entrada in std::fs::read_dir(dir).into_iter().flatten().flatten() {
        let nombre = entrada.file_name().to_string_lossy().into_owned();
        if !entrada.path().is_dir() || nombre.starts_with("demo-") {
            hallado.push(nombre);
        } else {
            hallado.extend(hecho_en(&entrada.path()));
        }
    }
    hallado
}

#[test]
fn no_crea_carpetas_ni_ejecuta_nada_del_proyecto() {
    let home = tempfile::tempdir().unwrap();
    let work = tempfile::tempdir().unwrap();
    let fuera = tempfile::tempdir().unwrap();
    let testigo = fuera.path().join("testigo");
    // Lo que en `jigd` encendería la ejecución aquí no cuenta.
    std::fs::write(
        home.path().join("jigd.toml"),
        "[server]\nhost_only = false\nprojects_widen_filter = true\n",
    )
    .unwrap();
    let server = abrir(&Ajustes::new(
        home.path().to_path_buf(),
        work.path().to_path_buf(),
    ))
    .unwrap();
    assert!(server.hosts_only());
    server.start();

    let creado = call(
        &server,
        0,
        "project_create",
        json!({"project": "demo", "files": [
            {"path": "jig.toml", "content": jig_toml(&testigo)},
            {"path": "a.txt", "content": "uno\n"},
        ]}),
    );
    assert_eq!(creado["ok"], true, "{creado}");
    // Ni creado por el socket nace con la ejecución encendida: importa si después se vuelve a un `jigd`.
    let copiado = call(
        &server,
        2,
        "project_copy",
        json!({"project": "demo", "as": "copia"}),
    );
    assert_eq!(copiado["ok"], true, "{copiado}");
    for (n, proyecto) in ["demo", "copia"].into_iter().enumerate() {
        let info = call(&server, 3 + n, "project_info", json!({"project": proyecto}));
        assert_eq!(info["result"]["server_exec"], false, "{proyecto}: {info}");
    }
    let entrado = call(
        &server,
        1,
        "land",
        json!({"project": "demo", "motive": "cambio",
               "files": [{"path": "a.txt", "content": "dos\n"}]}),
    );
    assert_eq!(entrado["ok"], true, "{entrado}");

    for (n, (op, args)) in [
        (
            "start",
            json!({"project": "demo", "task": "t", "agent": "a"}),
        ),
        ("import", json!({"project": "otro", "dir": fuera.path()})),
        ("land", json!({"folder": "demo-01", "motive": "x"})),
    ]
    .into_iter()
    .enumerate()
    {
        let rechazo = call(&server, 10 + n, op, args);
        assert_eq!(
            rechazo["error"]["details"]["reason"], "no_folders",
            "{op}: {rechazo}"
        );
    }

    // Todas las operaciones, con `project_delete` al final para que las demás encuentren el proyecto.
    let mut ops: Vec<&str> = OPERATIONS.to_vec();
    ops.sort_by_key(|op| *op == "project_delete");
    for (n, op) in ops.into_iter().enumerate() {
        call(&server, 100 + n, op, json!({"project": "demo"}));
    }
    std::thread::sleep(Duration::from_secs(3));

    assert!(!testigo.exists(), "se ejecutó una orden del proyecto");
    assert_eq!(hecho_en(work.path()), Vec::<String>::new());
    server.shutdown();
}

/// El programa no tiene de dónde lanzar un proceso: ni para saber si otro vive. El único es él mismo, para que el
/// buscador saque las definiciones sin arriesgar el servidor, y lo lanza `find-symbols` (`apart.rs`): sin entorno y sin
/// nada del proyecto en sus argumentos.
#[test]
fn el_codigo_de_jighubd_no_lanza_procesos() {
    let mut pendientes = vec![Path::new(env!("CARGO_MANIFEST_DIR")).join("src")];
    while let Some(carpeta) = pendientes.pop() {
        for entrada in std::fs::read_dir(carpeta).unwrap() {
            let ruta = entrada.unwrap().path();
            if ruta.is_dir() {
                pendientes.push(ruta);
                continue;
            }
            let texto = std::fs::read_to_string(&ruta).unwrap();
            for prohibido in ["process::Command", "Command::new"] {
                assert!(
                    !texto.contains(prohibido),
                    "{}: {prohibido}",
                    ruta.display()
                );
            }
        }
    }
}
