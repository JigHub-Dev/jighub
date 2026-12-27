//! El flujo de avisos de todos los proyectos (`GET /v1/events?all=1`), que lee al enterarse de una escritura y no a
//! reloj: quien se reconecta con su cursor no pierde ni repite nada, y quien pierde el acceso deja de recibir.

mod comun;

use std::sync::Arc;
use std::time::Duration;

use comun::{Casa, Flujo, ahora, crear, local};
use jighubd::Server;
use serde_json::{Value, json};

const TODO: &str = "/v1/events?all=1";

fn avisar(server: &Arc<Server>, proyecto: &str, marca: &str) {
    let proyecto = server.project(proyecto).unwrap();
    proyecto.emit("note", json!({"mark": marca}));
}

/// Las tramas enteras que se han visto: su `id` y, si traen, sus datos.
fn tramas(flujo: &Flujo) -> Vec<(String, Value)> {
    let mut enteras: Vec<&str> = flujo.visto.split("\n\n").collect();
    enteras.pop();
    let campo = |trama: &str, nombre: &str| {
        (trama.lines().find_map(|l| l.strip_prefix(nombre))).map(str::to_string)
    };
    enteras
        .into_iter()
        .filter_map(|trama| {
            let datos = campo(trama, "data: ").map_or(Value::Null, |d| {
                serde_json::from_str(&d).unwrap_or_else(|e| panic!("{e}: {trama}"))
            });
            Some((campo(trama, "id: ")?, datos))
        })
        .collect()
}

fn cursor(flujo: &Flujo) -> String {
    tramas(flujo).last().unwrap().0.clone()
}

/// El `seq` de cada nota de `proyecto`, en el orden en que llegaron.
fn notas(flujos: &[&Flujo], proyecto: &str) -> Vec<u64> {
    flujos
        .iter()
        .flat_map(|f| tramas(f))
        .filter(|(_, d)| d["type"] == "note" && d["project"] == proyecto)
        .map(|(_, d)| d["seq"].as_u64().unwrap())
        .collect()
}

#[test]
fn al_reconectar_no_se_pierde_ni_se_repite_ningun_aviso() {
    const CADA_UNO: u64 = 150;
    const NOMBRES: [&str; 3] = ["alfa", "beta", "gama"];
    let casa = Casa::nueva("");
    let server = casa.abrir();
    for nombre in NOMBRES {
        crear(&server, nombre);
    }
    let red = casa.servir(&server);
    let token = casa.token("lector", "all:read");

    let mut primero = Flujo::abrir(red, TODO, &token);
    let antes = NOMBRES.map(|n| server.project(n).unwrap().events().head());
    let escriben = NOMBRES.map(|nombre| {
        let server = Arc::clone(&server);
        std::thread::spawn(move || {
            for n in 1..=CADA_UNO {
                avisar(&server, nombre, &format!("{nombre}-{n}."));
                std::thread::sleep(Duration::from_millis(1));
            }
        })
    });
    // Se corta con las escrituras a medias.
    assert!(primero.esperar("event: note"), "{}", primero.visto);
    assert!(primero.esperar("\n\n"));
    let desde = cursor(&primero);
    let mut segundo = Flujo::abrir(red, &format!("{TODO}&after={desde}"), &token);
    for escribe in escriben {
        escribe.join().unwrap();
    }
    for nombre in NOMBRES {
        let ultimo = format!("{nombre}-{CADA_UNO}.");
        assert!(segundo.esperar(&ultimo), "falta {ultimo}");
    }
    segundo.durante(Duration::from_millis(200));
    for (nombre, cabeza) in NOMBRES.iter().zip(antes) {
        let todas: Vec<u64> = (cabeza + 1..=cabeza + CADA_UNO).collect();
        assert_eq!(notas(&[&primero, &segundo], nombre), todas, "{nombre}");
    }
    assert!(!segundo.visto.contains("event: reset"), "{}", segundo.visto);
    server.shutdown();
}

#[test]
fn tras_reiniciar_el_servidor_llega_lo_que_paso_sin_nadie_mirando() {
    let casa = Casa::nueva("");
    let token = casa.token("lector", "all:read");
    // Sin red: sus oyentes no sueltan el hogar mientras vive el proceso.
    let server = casa.abrir();
    crear(&server, "alfa");
    crear(&server, "beta");
    avisar(&server, "beta", "visto.");
    let desde = format!("v3.{:x}", jig_server::stamp());
    avisar(&server, "alfa", "en-ausencia.");
    drop(server);

    // Nadie ha abierto todavía el diario de `alfa` en este proceso: lo que falta sale de sus archivos.
    let server = casa.abrir();
    assert!(server.project("alfa").unwrap().events_if_open().is_none());
    let red = casa.servir(&server);
    let mut flujo = Flujo::abrir(red, &format!("{TODO}&after={desde}"), &token);
    assert!(flujo.esperar("en-ausencia."), "{}", flujo.visto);
    avisar(&server, "beta", "en-vivo.");
    assert!(flujo.esperar("en-vivo."), "{}", flujo.visto);
    assert!(!flujo.visto.contains("\"visto.\""), "{}", flujo.visto);
    server.shutdown();
}

#[test]
fn quien_pierde_el_acceso_deja_de_recibir() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "alfa");
    let red = casa.servir(&server);
    let mut cortado = Flujo::abrir(red, TODO, &casa.token("bot", "all:read"));
    let mut sigue = Flujo::abrir(red, TODO, &casa.token("otro", "all:read"));
    avisar(&server, "alfa", "antes.");
    assert!(cortado.esperar("antes."), "{}", cortado.visto);

    local(&server, "token_revoke", json!({"sub": "bot", "before": ahora()}));
    avisar(&server, "alfa", "despues.");
    assert!(sigue.esperar("despues."), "{}", sigue.visto);
    assert!(cortado.esperar("token_revoked"), "{}", cortado.visto);
    cortado.durante(Duration::from_secs(2));
    assert!(cortado.cerrado, "el flujo sigue abierto");
    assert!(!cortado.visto.contains("despues."), "{}", cortado.visto);
    server.shutdown();
}
