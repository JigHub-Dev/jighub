//! Por la red, quien no tiene alcance sobre un proyecto privado ni lo lee ni puede saber que existe: se le contesta
//! lo mismo que de uno que no existe, con las lecturas públicas apagadas (lo de fábrica) y encendidas.

mod comun;

use std::net::SocketAddr;
use std::time::Duration;

use comun::{Casa, Flujo, Respuesta, crear, entrar, get, local, post, publico};
use jig_server::{OPERATIONS, REF_KEYS};
use serde_json::{Value, json};

/// Del mismo largo: las respuestas se comparan cambiando el nombre pedido por `NOMBRE`.
const HAY: &str = "secreto";
const NO_HAY: &str = "fantasm";

const APAGADAS: &str = "";
const ENCENDIDAS: &str = "public_reads = true";

fn sin_nombre(mut r: Respuesta, nombre: &str) -> Respuesta {
    r.cuerpo = r.cuerpo.replace(nombre, "NOMBRE");
    for c in &mut r.cabeceras {
        *c = c.replace(nombre, "NOMBRE");
    }
    r
}

/// Las tres maneras de escribir cada nombre: el motor no distingue mayúsculas al buscar un proyecto.
fn nombres() -> [(String, String); 3] {
    let con_mayuscula = |n: &str| n[..1].to_uppercase() + &n[1..];
    [
        (HAY.into(), NO_HAY.into()),
        (HAY.to_uppercase(), NO_HAY.to_uppercase()),
        (con_mayuscula(HAY), con_mayuscula(NO_HAY)),
    ]
}

/// Cada diferencia entre pedir lo que hay y lo que no, por todas las rutas.
fn diferencias(red: SocketAddr, token: Option<&str>) -> Vec<String> {
    let mut halladas = Vec::new();
    let mut comparar = |que: String, a: Respuesta, b: Respuesta| {
        if a != b {
            halladas.push(format!(
                "{que}\n      hay:    {} {}\n      no hay: {} {}",
                a.estado, a.cuerpo, b.estado, b.cuerpo
            ));
        }
    };
    for (hay, no_hay) in nombres() {
        for op in OPERATIONS {
            for rico in [false, true] {
                let args = |nombre: &str| {
                    if rico {
                        json!({"project": nombre, "path": "a.txt", "tx": 1, "pattern": "uno", "inline": true,
                               "agent": "a", "motive": "m", "as": "copia", "confirm": nombre,
                               "files": [{"path": "b.txt", "content": "b\n"}]})
                    } else {
                        json!({"project": nombre})
                    }
                };
                comparar(
                    format!("POST {op} {hay} (rico: {rico})"),
                    sin_nombre(post(red, op, args(&hay), token), &hay),
                    sin_nombre(post(red, op, args(&no_hay), token), &no_hay),
                );
            }
        }
        for ruta in [
            "/v1/events?project={p}",
            "/v1/events?project={p}&trunk=x",
            "/v1/events?project={p}~x",
            "/v1/tip?project={p}",
            "/v1/tip?project={p}&since=0",
        ] {
            let pedir = |nombre: &str| get(red, &ruta.replace("{p}", nombre), token);
            comparar(
                format!("GET {ruta} {hay}"),
                sin_nombre(pedir(&hay), &hay),
                sin_nombre(pedir(&no_hay), &no_hay),
            );
        }
        // Nombrado como referencia desde un proyecto que sí se puede leer.
        for op in ["log", "show", "cat", "diff", "tree", "land"] {
            for clave in REF_KEYS {
                let args = |nombre: &str| {
                    let mut a =
                        json!({"project": "otro", "path": "a.txt", "agent": "a", "motive": "m"});
                    a[clave] = Value::String(format!("{nombre}@1"));
                    a
                };
                comparar(
                    format!("POST {op} otro con {clave} = {hay}@1"),
                    sin_nombre(post(red, op, args(&hay), token), &hay),
                    sin_nombre(post(red, op, args(&no_hay), token), &no_hay),
                );
            }
        }
    }
    halladas
}

fn indistinguibles(net: &str) {
    let casa = Casa::nueva(net);
    let server = casa.abrir();
    crear(&server, HAY);
    crear(&server, "otro");
    let red = casa.servir(&server);
    // Tiene alcance sobre otro proyecto y ninguno sobre el privado.
    let ajeno = casa.token("ajeno", "project:otro:*");
    let suyo = post(red, "log", json!({"project": "otro"}), Some(&ajeno));
    assert_eq!(suyo.estado, 200, "{suyo:?}");
    for (quien, token) in [
        ("token sin alcance", Some(ajeno.as_str())),
        ("anónimo", None),
    ] {
        let halladas = diferencias(red, token);
        assert!(
            halladas.is_empty(),
            "{quien}: {} respuestas delatan que {HAY} existe, p. ej.:\n    {}",
            halladas.len(),
            halladas[..halladas.len().min(6)].join("\n    ")
        );
    }
    server.shutdown();
}

#[test]
fn un_privado_es_como_uno_inexistente_con_las_publicas_apagadas() {
    indistinguibles(APAGADAS);
}

#[test]
fn un_privado_es_como_uno_inexistente_con_las_publicas_encendidas() {
    indistinguibles(ENCENDIDAS);
}

#[test]
fn las_listas_no_cambian_al_crear_un_privado() {
    for net in [APAGADAS, ENCENDIDAS] {
        let casa = Casa::nueva(net);
        let server = casa.abrir();
        crear(&server, "otro");
        let red = casa.servir(&server);
        let ajeno = casa.token("ajeno", "project:otro:*");
        let listas = || {
            let mut todas = Vec::new();
            for op in [
                "projects",
                "ping",
                "derivatives",
                "cuts",
                "stats",
                "notices",
                "freezes",
                "task_list",
            ] {
                for token in [Some(ajeno.as_str()), None] {
                    let mut r = post(red, op, json!({}), token);
                    // Lo que cambia solo, pase lo que pase.
                    if let Ok(mut v) = serde_json::from_str::<Value>(&r.cuerpo) {
                        for reloj in ["uptime_s", "now_ms", "time_ms"] {
                            if let Some(m) = v["result"].as_object_mut() {
                                m.remove(reloj);
                            }
                        }
                        r.cuerpo = v.to_string();
                    }
                    todas.push((op, token.is_some(), r));
                }
            }
            todas
        };
        let antes = listas();
        crear(&server, HAY);
        entrar(&server, HAY, "b.txt");
        for (antes, ahora) in antes.into_iter().zip(listas()) {
            assert_eq!(antes, ahora, "{net:?}");
            assert!(!ahora.2.cuerpo.contains(HAY), "{net:?}: {ahora:?}");
        }
        server.shutdown();
    }
}

#[test]
fn los_flujos_no_cuentan_nada_de_un_privado() {
    for net in [APAGADAS, ENCENDIDAS] {
        let casa = Casa::nueva(net);
        let server = casa.abrir();
        crear(&server, "otro");
        crear(&server, HAY);
        let red = casa.servir(&server);
        let ajeno = casa.token("ajeno", "project:otro:*");
        let mut todo = Flujo::abrir(red, "/v1/events?all=1", &ajeno);
        entrar(&server, HAY, "b.txt");
        crear(&server, "secreto2");
        local(
            &server,
            "project_delete",
            json!({"project": HAY, "confirm": HAY}),
        );
        entrar(&server, "otro", "b.txt");
        assert!(todo.esperar("cambio de otro"), "{net:?}: {}", todo.visto);
        todo.durante(Duration::from_millis(1500));
        assert!(!todo.visto.contains(HAY), "{net:?}: {}", todo.visto);
        server.shutdown();
    }
}

/// Lee el proyecto por todas las vías que da lo público: con un token sin alcance y sin token.
fn lecturas(red: SocketAddr, proyecto: &str, ajeno: &str) -> Vec<(String, Respuesta)> {
    let mut todas = Vec::new();
    for (op, mut args) in [
        ("log", json!({})),
        ("tree", json!({})),
        ("cat", json!({"path": "a.txt", "inline": true})),
        ("show", json!({"tx": 1})),
        ("blame", json!({"path": "a.txt"})),
        ("trunk_tree", json!({})),
        ("trunk_records", json!({})),
    ] {
        args["project"] = json!(proyecto);
        for (quien, token) in [("ajeno", Some(ajeno)), ("anónimo", None)] {
            todas.push((format!("{quien} {op}"), post(red, op, args.clone(), token)));
        }
    }
    todas
}

#[test]
fn las_lecturas_publicas_estan_apagadas_si_no_se_encienden() {
    let casa = Casa::nueva(APAGADAS);
    let server = casa.abrir();
    crear(&server, "vitrina");
    publico(&server, "vitrina", true);
    let red = casa.servir(&server);
    let ajeno = casa.token("ajeno", "project:otro:*");
    for (que, r) in lecturas(red, "vitrina", &ajeno) {
        assert!(matches!(r.estado, 401 | 403), "{que}: {r:?}");
    }
    let lista = post(red, "projects", json!({}), Some(&ajeno));
    assert!(!lista.cuerpo.contains("vitrina"), "{lista:?}");
    server.shutdown();
}

#[test]
fn al_pasar_a_privado_se_corta_al_momento() {
    let casa = Casa::nueva(ENCENDIDAS);
    let server = casa.abrir();
    crear(&server, "vitrina");
    crear(&server, "otro");
    publico(&server, "vitrina", true);
    let red = casa.servir(&server);
    let ajeno = casa.token("ajeno", "project:otro:*");
    for (que, r) in lecturas(red, "vitrina", &ajeno) {
        assert_eq!(r.estado, 200, "{que}: {r:?}");
    }
    let lista = post(red, "projects", json!({}), Some(&ajeno));
    assert!(lista.cuerpo.contains("vitrina"), "{lista:?}");

    // Lo público no da ningún flujo: ni el del proyecto ni sus avisos en el de todos, así que no hay ninguno abierto
    // que quede sin cortar.
    let flujo = get(red, "/v1/events?project=vitrina", Some(&ajeno));
    assert_eq!(flujo.estado, 403, "{flujo:?}");
    assert_eq!(get(red, "/v1/events?project=vitrina", None).estado, 401);
    let mut todo = Flujo::abrir(red, "/v1/events?all=1", &ajeno);
    entrar(&server, "vitrina", "b.txt");
    entrar(&server, "otro", "b.txt");
    assert!(todo.esperar("cambio de otro"), "{}", todo.visto);
    todo.durante(Duration::from_millis(1500));
    assert!(!todo.visto.contains("vitrina"), "{}", todo.visto);

    publico(&server, "vitrina", false);
    for (que, r) in lecturas(red, "vitrina", &ajeno) {
        assert!(matches!(r.estado, 401 | 403), "{que}: {r:?}");
        assert!(!r.cuerpo.contains("uno"), "{que}: {r:?}");
    }
    let lista = post(red, "projects", json!({}), Some(&ajeno));
    assert!(!lista.cuerpo.contains("vitrina"), "{lista:?}");
    server.shutdown();
}

#[test]
fn un_proyecto_borrado_no_se_lee() {
    let casa = Casa::nueva(ENCENDIDAS);
    let server = casa.abrir();
    crear(&server, "borrado");
    publico(&server, "borrado", true);
    let red = casa.servir(&server);
    let ajeno = casa.token("ajeno", "project:otro:*");
    let lector = casa.token("lector", "project:borrado:read");
    let suyas = || {
        ["log", "tree", "cat", "trunk_records", "project_info"].map(|op| {
            let mut args = json!({"project": "borrado", "inline": true});
            if op == "cat" {
                args["path"] = json!("a.txt");
            }
            (op, post(red, op, args, Some(&lector)))
        })
    };
    for (op, r) in suyas() {
        assert_eq!(r.estado, 200, "{op}: {r:?}");
    }
    let mut suyo = Flujo::abrir(red, "/v1/events?project=borrado", &lector);
    let mut todos = Flujo::abrir(red, "/v1/events?all=1", &lector);

    local(
        &server,
        "project_delete",
        json!({"project": "borrado", "confirm": "borrado"}),
    );

    assert!(suyo.esperar("project_gone"), "{}", suyo.visto);
    assert!(
        suyo.esperar("\r\n0\r\n"),
        "el flujo sigue abierto: {}",
        suyo.visto
    );
    todos.durante(Duration::from_millis(1500));
    for (op, r) in suyas() {
        assert_eq!(r.estado, 404, "{op}: {r:?}");
    }
    for (que, r) in lecturas(red, "borrado", &ajeno) {
        assert!(matches!(r.estado, 401 | 403), "{que}: {r:?}");
    }
    let lista = post(red, "projects", json!({}), Some(&lector));
    assert!(!lista.cuerpo.contains("\"borrado\""), "{lista:?}");
    // Otro proyecto con ese nombre no se cuela por los flujos que quedaban del viejo.
    crear(&server, "borrado");
    entrar(&server, "borrado", "nuevo.txt");
    suyo.durante(Duration::from_millis(500));
    assert!(!suyo.visto.contains("cambio de borrado"), "{}", suyo.visto);
    server.shutdown();
}

/// Un proyecto que no se recupera al arrancar queda apartado: el servidor sirve los demás y de este, nada.
#[test]
fn un_proyecto_apartado_al_arrancar_no_se_lee() {
    let casa = Casa::nueva(ENCENDIDAS);
    let server = casa.abrir();
    crear(&server, "apartado");
    crear(&server, "otro");
    publico(&server, "apartado", true);
    let fichas = server.project("apartado").unwrap().cards_dir();
    drop(server);
    // Sus fichas de carpetas no se pueden leer: un archivo donde va el directorio.
    let _ = std::fs::remove_dir_all(&fichas);
    std::fs::write(&fichas, "no es un directorio").unwrap();

    let server = casa.abrir();
    assert!(server.project("apartado").is_err(), "no quedó apartado");
    let red = casa.servir(&server);
    let ajeno = casa.token("ajeno", "project:otro:*");
    let lector = casa.token("lector", "project:apartado:read");
    for (que, r) in lecturas(red, "apartado", &ajeno) {
        assert!(matches!(r.estado, 401 | 403), "{que}: {r:?}");
    }
    for op in ["log", "tree", "cat", "trunk_records"] {
        let mut args = json!({"project": "apartado", "inline": true});
        if op == "cat" {
            args["path"] = json!("a.txt");
        }
        let r = post(red, op, args, Some(&lector));
        assert!(r.estado >= 400, "{op}: {r:?}");
    }
    let lista = post(red, "projects", json!({}), Some(&ajeno));
    assert!(!lista.cuerpo.contains("apartado"), "{lista:?}");
    server.shutdown();
}
