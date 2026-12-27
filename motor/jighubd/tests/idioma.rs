//! Lo que la red rechaza se dice en el idioma de la petición; el código y los campos, con los que decide un programa,
//! son los mismos.

mod comun;

use comun::{Casa, crear, get, post_con};
use serde_json::{Value, json};

#[test]
fn un_rechazo_cambia_de_idioma_y_no_de_campos() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);
    let lee = casa.token("lee", "project:demo:read");
    let todo = casa.token("todo", "all:admin");
    // El primero lo niega la red por permiso y el segundo es solo de jighubd.
    for (op, token, es, en) in [
        ("land", &lee, "el token", "the token"),
        (
            "project_server_exec",
            &todo,
            "este servidor no ejecuta",
            "this server runs no",
        ),
    ] {
        let pide = |mas: Value| {
            let r = post_con(red, op, json!({"project": "demo"}), mas, Some(token));
            let mut error = serde_json::from_str::<Value>(&r.cuerpo).unwrap()["error"].take();
            let dicho = error["message"].take().as_str().unwrap().to_string();
            (r.estado, dicho, error)
        };
        let (estado, callado, campos) = pide(json!({}));
        assert!(callado.starts_with(es), "{op}: {callado}");
        assert!(campos["details"]["reason"].is_string(), "{op}: {campos}");
        let (estado_es, dicho_es, campos_es) = pide(json!({"lang": "es"}));
        assert_eq!(
            (estado_es, &dicho_es, &campos_es),
            (estado, &callado, &campos)
        );
        let (estado_en, dicho_en, campos_en) = pide(json!({"lang": "en"}));
        assert!(dicho_en.starts_with(en), "{op}: {dicho_en}");
        assert_eq!((estado_en, &campos_en), (estado, &campos), "{op}");
    }
    server.shutdown();
}

/// Lo que se rechaza sin cuerpo sigue la cabecera `Accept-Language` y, sin ella, va en inglés.
#[test]
fn sin_cuerpo_manda_la_cabecera() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    let red = casa.servir(&server);
    let lee = casa.token("lee", "project:demo:read");
    // La cabecera va detrás del token, en su misma línea de `comun`.
    let con = |idioma: &str| format!("{lee}\r\naccept-language: {idioma}");
    let pide = |ruta: &str, token: &str| {
        let r = get(red, ruta, Some(token));
        let error = serde_json::from_str::<Value>(&r.cuerpo).unwrap()["error"].take();
        let dicho = error["message"].as_str().unwrap().to_string();
        (r.estado, dicho, error["details"].clone())
    };
    let falta = json!({"reason": "missing_argument", "argument": "project"});
    let ruta = json!({"reason": "unknown_route"});
    for (camino, estado, campos) in [("/v1/tip", 400, &falta), ("/nada", 404, &ruta)] {
        let callado = pide(camino, &lee);
        assert_eq!((callado.0, &callado.2), (estado, campos), "{camino}");
        assert_eq!(pide(camino, &con("en-US,en;q=0.9")), callado, "{camino}");
        let es = pide(camino, &con("es-ES,es;q=0.9"));
        assert_eq!((es.0, &es.2), (estado, campos), "{camino}");
        assert_ne!(es.1, callado.1, "{camino}");
    }
    server.shutdown();
}
