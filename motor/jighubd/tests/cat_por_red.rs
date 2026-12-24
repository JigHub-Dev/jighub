//! Lo que responde el servidor por red: el contenido y nada más. Por el socket local va como siempre.

mod comun;

use std::net::SocketAddr;

use comun::{Casa, crear, local, post};
use serde_json::{Value, json};

fn cat(red: SocketAddr, token: &str, args: Value) -> Value {
    let r = post(red, "cat", args, Some(token));
    assert_eq!(r.estado, 200, "{}", r.estado);
    let v: Value = serde_json::from_str(&r.cuerpo).unwrap();
    v["result"].clone()
}

#[test]
fn por_red_va_el_contenido_entero_y_tambien_por_partes() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let grande = "0123456789abcde\n".repeat(65_536);
    local(
        &server,
        "land",
        json!({"project": "demo", "agent": "a", "motive": "archivo grande",
               "files": [{"path": "grande.txt", "content": grande}]}),
    );
    let red = casa.servir(&server);
    let lector = casa.token("lector", "project:demo:read");

    for inline in [false, true] {
        let dicho = cat(
            red,
            &lector,
            json!({"project": "demo", "path": "a.txt", "inline": inline}),
        );
        assert!(dicho.get("blob").is_none());
        assert_eq!(dicho["size"], 4);
        assert_eq!(dicho.get("content").is_some(), inline);
    }

    let mut junto = String::new();
    let mut partes = 0;
    loop {
        let dicho = cat(
            red,
            &lector,
            json!({"project": "demo", "path": "grande.txt", "inline": true,
                   "offset": junto.len(), "length": 300_000}),
        );
        assert!(dicho.get("blob").is_none());
        junto.push_str(dicho["content"].as_str().unwrap());
        partes += 1;
        if dicho["eof"] == true {
            break;
        }
    }
    assert!(partes > 1);
    assert!(junto == grande, "{} de {}", junto.len(), grande.len());

    let aqui = local(&server, "cat", json!({"project": "demo", "path": "a.txt"}));
    assert!(aqui["result"]["blob"].is_string());

    let admin = casa.token("admin", "all:admin");
    let r = post(red, "health", json!({}), Some(&admin));
    assert_eq!(r.estado, 200, "{}", r.estado);
    let salud: Value = serde_json::from_str(&r.cuerpo).unwrap();
    assert!(salud["result"]["server"].get("home").is_none());
    assert!(local(&server, "health", json!({}))["result"]["server"]["home"].is_string());
}
