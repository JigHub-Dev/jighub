//! La presencia por red: los eventos llevan solo lo que cada quien puede ver, y cada persona tiene un tope de filas.

mod comun;

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::time::Duration;

use comun::{Casa, Flujo, Respuesta, crear, post};
use serde_json::{Value, json};

fn anunciar(red: SocketAddr, token: &str, mas: Value) -> Respuesta {
    let mut args = json!({"project": "demo", "agent": "a", "task": "t", "base": 1});
    for (clave, valor) in mas.as_object().unwrap() {
        args[clave] = valor.clone();
    }
    post(red, "presence", args, Some(token))
}

fn resultado(r: &Respuesta) -> Value {
    assert_eq!(r.estado, 200, "{r:?}");
    let v: Value = serde_json::from_str(&r.cuerpo).unwrap();
    v["result"].clone()
}

fn diario(red: SocketAddr, token: &str) -> String {
    let args = json!({"project": "demo", "after": 0});
    resultado(&post(red, "events", args, Some(token)))["events"].to_string()
}

#[test]
fn los_eventos_llevan_solo_lo_que_cada_quien_puede_ver() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);
    let jefa = casa.token("jefa", "project:demo:*");
    let ayudante = casa.token("ayudante", "project:demo:*");
    let lector = casa.token("lector", "project:demo:read");

    let mut flujo = Flujo::abrir(red, "/v1/events?project=demo", &lector);
    let mut todos = Flujo::abrir(red, "/v1/events?all=1", &lector);
    let fila = resultado(&anunciar(red, &jefa, json!({"task": "encargo-uno"})));
    let hija = json!({"task": "encargo-dos", "parent": fila["id"]});
    resultado(&anunciar(red, &ayudante, hija));
    let fin = json!({"end": {"unlanded": 0}});
    resultado(&anunciar(red, &ayudante, fin));

    let suyo = diario(red, &jefa);
    for dicho in [
        "child_started",
        "child_finished",
        "encargo-dos",
        "ayudante",
        "jefa",
    ] {
        assert!(suyo.contains(dicho), "falta {dicho}: {suyo}");
    }
    let visto = diario(red, &lector);
    assert!(flujo.esperar("child_finished"), "{}", flujo.visto);
    assert!(todos.esperar("child_finished"), "{}", todos.visto);
    for texto in [&visto, &flujo.visto, &todos.visto] {
        assert!(texto.contains("child_started"), "{texto}");
        for callado in ["encargo-", "ayudante", "jefa"] {
            assert!(!texto.contains(callado), "sobra {callado}: {texto}");
        }
    }
}

#[test]
fn cada_persona_tiene_un_tope_de_filas() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    crear(&server, "otro");
    let red = casa.servir(&server);
    let todo = "project:demo:* project:otro:*";
    let ana = casa.token_con("ana", todo, json!({"human": "ana"}));
    let beto = casa.token_con("beto", todo, json!({"human": "beto"}));

    for i in 0..64 {
        let proyecto = if i % 2 == 0 { "demo" } else { "otro" };
        let mas = json!({"project": proyecto, "agent": format!("a{i}")});
        resultado(&anunciar(red, &ana, mas));
    }
    let de_mas = anunciar(red, &ana, json!({"agent": "uno-mas"}));
    assert_eq!(de_mas.estado, 429, "{de_mas:?}");
    assert!(de_mas.cuerpo.contains("presence_rows"), "{de_mas:?}");

    // Un latido de una que ya está, otra persona y el hueco que deja la que termina.
    resultado(&anunciar(red, &ana, json!({"agent": "a0"})));
    resultado(&anunciar(red, &beto, json!({"agent": "uno-mas"})));
    let fin = json!({"agent": "a0", "end": {"unlanded": 0}});
    resultado(&anunciar(red, &ana, fin));
    resultado(&anunciar(red, &ana, json!({"agent": "uno-mas"})));
}

#[test]
fn un_cuerpo_de_presencia_pasa_de_1_mib_y_no_entra() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);
    let token = casa.token("jefa", "project:demo:*");

    // Basta con decir el largo: se niega antes de leer el cuerpo.
    let mut conexion = TcpStream::connect(red).unwrap();
    conexion
        .set_read_timeout(Some(Duration::from_secs(20)))
        .unwrap();
    write!(
        conexion,
        "POST /v1/presence HTTP/1.1\r\nhost: motor.test\r\nauthorization: Bearer {token}\r\n\
         content-type: application/json\r\ncontent-length: {}\r\nconnection: close\r\n\r\n",
        1024 * 1024 + 1
    )
    .unwrap();
    let mut texto = Vec::new();
    if let Err(e) = conexion.read_to_end(&mut texto) {
        assert!(!texto.is_empty(), "sin respuesta: {e}");
    }
    let texto = String::from_utf8_lossy(&texto);
    assert!(texto.starts_with("HTTP/1.1 413"), "{texto}");
}
