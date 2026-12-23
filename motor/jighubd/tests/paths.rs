//! La reclamación `paths` de un token acota por la red las rutas que puede cambiar, y el cliente no la amplía.

mod comun;

use std::net::SocketAddr;

use comun::{Casa, Respuesta, crear, post, post_con};
use serde_json::{Value, json};

fn entrar(red: SocketAddr, token: &str, files: Value) -> Respuesta {
    let args = json!({"project": "demo", "agent": "a", "motive": "m", "files": files});
    post(red, "land", args, Some(token))
}

fn punta(red: SocketAddr, token: &str) -> String {
    let r = post(red, "log", json!({"project": "demo"}), Some(token));
    assert_eq!(r.estado, 200, "{r:?}");
    let v: Value = serde_json::from_str(&r.cuerpo).unwrap();
    v["result"].to_string()
}

fn cortado(r: &Respuesta) {
    assert_eq!(r.estado, 403, "{r:?}");
    let v: Value = serde_json::from_str(&r.cuerpo).unwrap();
    assert_eq!(v["error"]["details"]["reason"], "path_scope", "{r:?}");
}

#[test]
fn paths_acota_lo_que_cambia_un_token() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);
    let con =
        |sub: &str, paths: Value| casa.token_con(sub, "project:demo:*", json!({"paths": paths}));
    let bot = con("bot", json!(["docs/**"]));
    let jefa = casa.token("jefa", "project:demo:*");

    let ping = post(red, "ping", json!({}), Some(&bot));
    assert!(ping.cuerpo.contains("\"token_paths\""), "{ping:?}");

    let r = entrar(
        red,
        &bot,
        json!([{"path": "docs/a.md", "content": "hola\n"}]),
    );
    assert_eq!(r.estado, 200, "{r:?}");

    let antes = punta(red, &jefa);
    for files in [
        json!([{"path": "src/x.txt", "content": "x\n"}]),
        json!([{"path": "a.txt", "content": "otra\n"}]),
        json!([{"path": "a.txt", "delete": true}]),
        json!([{"path": "docs/b.md", "content": "b\n"}, {"path": "b.txt", "content": "b\n"}]),
    ] {
        cortado(&entrar(red, &bot, files));
    }

    // Ni al lado de `args` ni dentro puede el cliente escribirse otro límite.
    let todo = json!({"globs": ["**"], "show": true});
    let args = json!({"project": "demo", "agent": "a", "motive": "m", "path_limit": todo,
                      "caller": {"path_limit": todo},
                      "files": [{"path": "b.txt", "content": "b\n"}]});
    let mas = json!({"path_limit": todo, "paths": ["**"]});
    cortado(&post_con(red, "land", args, mas, Some(&bot)));
    assert_eq!(punta(red, &jefa), antes, "algo entró");

    // Lo que el cliente mande se tira: a quien no tiene límite tampoco se le pone.
    let args = json!({"project": "demo", "agent": "a", "motive": "m",
                      "files": [{"path": "libre.txt", "content": "l\n"}]});
    let mas = json!({"path_limit": {"globs": [], "show": false}});
    let r = post_con(red, "land", args, mas, Some(&jefa));
    assert_eq!(r.estado, 200, "{r:?}");

    // Deshacer un cambio también cambia rutas. `@3` es el de `libre.txt`.
    let args = json!({"project": "demo", "agent": "a", "motive": "m", "tx": 3});
    // Revertir pide además una persona.
    let de_ana = casa.token_con(
        "bot",
        "project:demo:*",
        json!({"paths": ["docs/**"], "human": "ana"}),
    );
    cortado(&post(red, "revert", args, Some(&de_ana)));

    // Una lista vacía no es «sin límite»: no deja cambiar nada, pero sí leer.
    let nada = con("nada", json!([]));
    cortado(&entrar(
        red,
        &nada,
        json!([{"path": "docs/c.md", "content": "c\n"}]),
    ));
    punta(red, &nada);

    // Un patrón que no se entiende, o que no es una lista, niega el token; nunca lo deja sin límite.
    for paths in [json!(["docs/["]), json!("docs/**"), json!([1])] {
        let r = entrar(
            red,
            &con("roto", paths.clone()),
            json!([{"path": "b.txt", "content": "b\n"}]),
        );
        assert_eq!(r.estado, 401, "{paths}: {r:?}");
    }
    server.shutdown();
}
