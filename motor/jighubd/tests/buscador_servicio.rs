//! El buscador de verdad: quién recibe respuesta por la red, borrar y recrear, un índice dañado o que no se puede
//! escribir, el retraso y los topes.

mod comun;

use std::sync::Arc;
use std::time::{Duration, Instant};

use comun::{Casa, Respuesta, crear, local, post, publico};
use jig_server::Leave;
use jig_types::{ErrorCode, JigError};
use jighubd::buscador::{CARPETA, Indices};
use jighubd::{Buscador, Server};
use serde_json::{Value, json};

const PLAZO: Duration = Duration::from_secs(60);

fn montar() -> (Casa, Arc<Server>, Indices) {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    let indices = Indices::nuevo(casa.home.path());
    (casa, server, indices)
}

fn escribir(server: &Arc<Server>, proyecto: &str, ruta: &str, texto: &str) {
    local(
        server,
        "land",
        json!({"project": proyecto, "agent": "a", "motive": "cambio", "replace": [ruta],
               "files": [{"path": ruta, "content": texto}]}),
    );
}

fn hasta(que: &str, mut listo: impl FnMut() -> bool) {
    let fin = Instant::now() + PLAZO;
    while !listo() {
        assert!(Instant::now() < fin, "no llegó: {que}");
        std::thread::sleep(Duration::from_millis(20));
    }
}

fn quieto(indices: &Indices) {
    hasta("el índice", || !indices.estado().ocupado);
}

fn indexar(server: &Arc<Server>, indices: &Indices, proyecto: &str) {
    indices.cambio(&server.project(proyecto).unwrap());
    quieto(indices);
}

fn pedir(
    server: &Arc<Server>,
    indices: &Indices,
    proyecto: &str,
    args: Value,
) -> Result<Value, JigError> {
    let tronco = server.project(proyecto).unwrap();
    indices.buscar(&tronco, &args, &Leave::default())
}

fn buscar(server: &Arc<Server>, indices: &Indices, proyecto: &str, texto: &str) -> Value {
    pedir(server, indices, proyecto, json!({"query": texto})).unwrap()
}

fn rutas(respuesta: &Value) -> Vec<&str> {
    let archivos = respuesta["files"].as_array().unwrap().iter();
    archivos.map(|a| a["path"].as_str().unwrap()).collect()
}

#[test]
fn sin_permiso_de_lectura_es_como_si_el_proyecto_no_existiera() {
    let casa = Casa::nueva("public_reads = true");
    let server = casa.abrir();
    let indices = Arc::new(Indices::nuevo(casa.home.path()));
    let red = casa.servir_con(&server, Some(indices.clone()));
    let ajeno = casa.token("ajeno", "project:otro:read");
    let lee = casa.token("lee", "project:demo:read");
    let preguntas = [
        json!({"query": "aguja"}),
        json!({"query": "aguja", "zorro": 1}),
        json!({"query": ""}),
        json!({"query": "aguja", "at": 9999}),
        json!({"query": "aguja", "trunk": "no"}),
    ];
    let negativas = |proyecto: &str| -> Vec<Respuesta> {
        let mut todas = Vec::new();
        for token in [Some(ajeno.as_str()), None] {
            for pregunta in &preguntas {
                let mut args = pregunta.clone();
                args["project"] = json!(proyecto);
                let r = post(red, "code_search", args, token);
                assert!(matches!(r.estado, 401 | 403), "{pregunta}: {}", r.cuerpo);
                todas.push(r);
            }
        }
        todas
    };
    let antes = negativas("demo");

    crear(&server, "demo");
    let reglas = "[export]\nprivate = [\"secreto/**\"]\n";
    escribir(&server, "demo", "jig.toml", reglas);
    escribir(&server, "demo", "secreto/clave.txt", "aguja\n");
    publico(&server, "demo", true);
    assert_eq!(negativas("demo"), antes);

    let args = json!({"project": "demo", "query": "aguja"});
    hasta("el índice", || {
        let r = post(red, "code_search", args.clone(), Some(&lee));
        r.cuerpo.contains("secreto/clave.txt") && !indices.estado().ocupado
    });
    assert!(indices.estado().construcciones > 0);
    assert_eq!(negativas("demo"), antes);
    // El mismo texto que para un nombre que no existe.
    for (de_demo, de_nadie) in antes.iter().zip(negativas("nada")) {
        assert_eq!(de_demo.estado, de_nadie.estado);
        assert_eq!(de_demo.cuerpo.replace("demo", "nada"), de_nadie.cuerpo);
    }
    server.shutdown();
}

#[test]
fn uno_recreado_con_el_mismo_nombre_no_usa_el_indice_del_anterior() {
    let (casa, server, indices) = montar();
    let carpeta = casa.home.path().join(CARPETA).join("p");
    let borrar = || {
        local(
            &server,
            "project_delete",
            json!({"project": "p", "confirm": "p"}),
        )
    };
    crear(&server, "p");
    escribir(&server, "p", "viejo.txt", "tesoro\n");
    // Empaquetado, lo que ya está abierto se sigue pudiendo leer después de borrar el proyecto.
    local(
        &server,
        "gc",
        json!({"project": "p", "grace_s": 0, "repack": true}),
    );
    indexar(&server, &indices, "p");
    assert_eq!(
        rutas(&buscar(&server, &indices, "p", "tesoro")),
        ["viejo.txt"]
    );

    // Sin avisar del borrado: la identidad basta. El nuevo llega al mismo @N, donde el índice viejo tiene el archivo.
    borrar();
    crear(&server, "p");
    escribir(&server, "p", "nuevo.txt", "otra cosa\n");
    assert!(rutas(&buscar(&server, &indices, "p", "tesoro")).is_empty());
    quieto(&indices);
    assert!(rutas(&buscar(&server, &indices, "p", "tesoro")).is_empty());

    borrar();
    indices.repasar(&server.all_instances());
    hasta("el borrado del índice", || !carpeta.exists());
}

#[test]
fn repasar_no_rehace_lo_que_no_cambio() {
    let (_casa, server, indices) = montar();
    crear(&server, "p");
    let repasar = || {
        indices.repasar(&server.all_instances());
        quieto(&indices);
        indices.estado().construcciones
    };
    assert_eq!(repasar(), 1);
    assert_eq!(repasar(), 1);
    escribir(&server, "p", "v.txt", "aguja\n");
    assert_eq!(repasar(), 2);
}

#[test]
fn borrar_solo_toca_lo_que_hay_dentro_de_su_carpeta() {
    let (casa, server, indices) = montar();
    let fuera = tempfile::tempdir().unwrap();
    std::fs::write(fuera.path().join("intacto"), "x").unwrap();
    let carpeta = casa.home.path().join(CARPETA);
    std::fs::create_dir_all(&carpeta).unwrap();
    std::os::unix::fs::symlink(fuera.path(), carpeta.join("no-existe")).unwrap();
    std::os::unix::fs::symlink(fuera.path(), carpeta.join(".raro")).unwrap();
    crear(&server, "p");
    std::os::unix::fs::symlink(fuera.path(), carpeta.join("p")).unwrap();
    indices.repasar(&server.all_instances());
    quieto(&indices);
    assert!(fuera.path().join("intacto").exists());
    assert!(!fuera.path().join("CURRENT").exists());
    assert!(!carpeta.join("no-existe").is_symlink() && !carpeta.join(".raro").is_symlink());
    assert!(carpeta.join("p").is_dir() && !carpeta.join("p").is_symlink());
}

#[test]
fn un_indice_danado_se_rehace() {
    let (casa, server, indices) = montar();
    crear(&server, "p");
    escribir(&server, "p", "v.txt", "aguja\n");
    indexar(&server, &indices, "p");
    let mut danados = 0;
    for e in std::fs::read_dir(casa.home.path().join(CARPETA).join("p")).unwrap() {
        let ruta = e.unwrap().path();
        if ruta.extension().is_some_and(|x| x == "seg") {
            std::fs::write(ruta, "basura").unwrap();
            danados += 1;
        }
    }
    assert!(danados > 0);
    assert_eq!(buscar(&server, &indices, "p", "aguja")["state"], "building");
    quieto(&indices);
    assert_eq!(rutas(&buscar(&server, &indices, "p", "aguja")), ["v.txt"]);
}

#[test]
fn sin_donde_escribir_el_indice_los_cambios_entran_igual() {
    let (casa, server, indices) = montar();
    let carpeta = casa.home.path().join(CARPETA);
    std::fs::write(&carpeta, "esto no es una carpeta").unwrap();
    crear(&server, "p");
    indices.cambio(&server.project("p").unwrap());
    hasta("el fallo", || indices.estado().fallidas > 0);
    escribir(&server, "p", "v.txt", "aguja\n");
    indices.cambio(&server.project("p").unwrap());
    assert_eq!(buscar(&server, &indices, "p", "aguja")["state"], "building");

    std::fs::remove_file(&carpeta).unwrap();
    hasta("el reintento", || {
        buscar(&server, &indices, "p", "aguja")["state"] == "ready"
    });
}

#[test]
fn lo_que_falta_por_indexar_se_lee_a_mano_hasta_200_cambios() {
    let (_casa, server, indices) = montar();
    crear(&server, "p");
    indexar(&server, &indices, "p");
    escribir(&server, "p", "nuevo.txt", "aguja\n");
    let visto = buscar(&server, &indices, "p", "aguja");
    assert_eq!(visto["state"], "ready");
    assert_eq!(rutas(&visto), ["nuevo.txt"]);

    quieto(&indices);
    for i in 0..201 {
        escribir(&server, "p", "n.txt", &format!("{i}\n"));
    }
    assert_eq!(buscar(&server, &indices, "p", "aguja")["state"], "building");
    quieto(&indices);
    assert_eq!(buscar(&server, &indices, "p", "aguja")["state"], "ready");
}

#[test]
fn lo_pedido_se_comprueba_y_el_error_no_lo_repite() {
    let (_casa, server, indices) = montar();
    crear(&server, "p");
    indexar(&server, &indices, "p");
    for args in [
        json!({"query": "zorro", "zorro": 1}),
        json!({"query": "zorro".repeat(101)}),
        json!({"query": "zorro", "max_files": 201}),
        json!({"query": "zorro(", "regex": true}),
    ] {
        let e = pedir(&server, &indices, "p", args.clone()).unwrap_err();
        assert_eq!(e.code, ErrorCode::InvalidArgument, "{args}");
        assert!(!e.message.contains("zorro"), "{}", e.message);
    }
    let e = pedir(&server, &indices, "p", json!({"query": "uno", "at": 9})).unwrap_err();
    assert_eq!(e.code, ErrorCode::NotFound);
}
