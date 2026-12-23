//! `[net.limits] copy_reads_per_identity`: por la red, cada persona no tiene más que ese número de turnos de copia.

mod comun;

use std::net::SocketAddr;

use comun::{Casa, Respuesta, crear, post};
use serde_json::{Value, json};

fn blobs(red: SocketAddr, token: &str, cuantos: usize) -> Respuesta {
    let args = json!({"project": "demo", "tx": 1, "hashes": vec!["0".repeat(64); cuantos]});
    post(red, "trunk_blobs", args, Some(token))
}

fn ocupado(r: &Respuesta) -> bool {
    let v: Value = serde_json::from_str(&r.cuerpo).unwrap_or(Value::Null);
    v["error"]["code"] == "Busy"
}

#[test]
fn una_persona_no_pasa_de_sus_turnos_de_copia() {
    let casa = Casa::con_topes("copy_reads_per_identity = 1");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);
    let ana = casa.token("ana", "project:demo:read");
    let bob = casa.token("bob", "project:demo:read");

    // El turno de `ana` queda cogido; la red la nombra por su emisor y su `sub`.
    let turno = server
        .copy_read("https://emisor.test\ns\nana", false)
        .unwrap();
    let r = blobs(red, &ana, 100);
    assert!(ocupado(&r), "{r:?}");
    let r = blobs(red, &bob, 100);
    assert!(!ocupado(&r), "{r:?}");
    // Ponerse al día no es copiar y no se acota.
    let r = blobs(red, &ana, 1);
    assert!(!ocupado(&r), "{r:?}");

    drop(turno);
    let r = blobs(red, &ana, 100);
    assert!(!ocupado(&r), "{r:?}");
    server.shutdown();
}
