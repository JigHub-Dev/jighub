//! Las definiciones, con el programa entero: las saca otro proceso, que es este mismo programa.

mod comun;

use std::io::{BufRead, BufReader, Read};
use std::net::SocketAddr;
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use comun::{Casa, local, post};
use serde_json::{Value, json};

struct Programa(Child);

impl Drop for Programa {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

fn arrancar(casa: &Casa) -> (Programa, SocketAddr) {
    let mut hijo = Command::new(env!("CARGO_BIN_EXE_jighubd"))
        .arg("--home")
        .arg(casa.home.path())
        .arg("--work")
        .arg(casa.home.path().join("trabajo"))
        .env("JIGHUBD_CODE_SEARCH", "true")
        .env("JIG_DIE_WITH_PID", std::process::id().to_string())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    let mut salida = BufReader::new(hijo.stderr.take().unwrap()).lines();
    let programa = Programa(hijo);
    let red = salida
        .by_ref()
        .map(Result::unwrap)
        .find_map(|l| {
            l.strip_prefix("jighubd: red HTTP (proxy) en ")?
                .parse()
                .ok()
        })
        .expect("la red");
    // Que nunca se quede sin quien lea lo que escribe.
    std::thread::spawn(move || salida.for_each(drop));
    (programa, red)
}

#[test]
fn las_saca_otro_proceso_y_el_indice_las_guarda() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    local(
        &server,
        "project_create",
        json!({"project": "demo", "files": [
            {"path": "a.rs", "content": "/// Suma.\npub fn aguja_uno() {}\n"},
            {"path": "b.py", "content": "class AgujaDos:\n    pass\n"},
        ]}),
    );
    server.shutdown();
    drop(server);

    let (mut programa, red) = arrancar(&casa);
    let token = casa.token("lee", "project:demo:read");
    let args = json!({"project": "demo", "query": "aguja", "kind": "definitions"});
    let fin = Instant::now() + Duration::from_secs(60);
    // Primero sin índice y luego con él: lo mismo.
    for con_indice in [false, true] {
        loop {
            let r = post(red, "code_search", args.clone(), Some(&token));
            let cuerpo: Value = serde_json::from_str(&r.cuerpo).unwrap();
            let archivos = cuerpo["result"]["files"].as_array().expect(&r.cuerpo);
            let vistas: Vec<_> = archivos
                .iter()
                .map(|a| (&a["path"], &a["defs"][0]["name"], &a["defs"][0]["start"]))
                .collect();
            assert_eq!(
                json!(vistas),
                json!([["a.rs", "aguja_uno", 1], ["b.py", "AgujaDos", 1]])
            );
            if !con_indice || cuerpo["result"]["indexed"] == true {
                break;
            }
            assert!(Instant::now() < fin, "no llegó el índice");
            std::thread::sleep(Duration::from_millis(50));
        }
    }
    assert!(
        programa.0.try_wait().unwrap().is_none(),
        "el servidor sigue"
    );
}

#[test]
fn el_proceso_aparte_acaba_cuando_nadie_le_pide() {
    let mut hijo = Command::new(env!("CARGO_BIN_EXE_jighubd"))
        .arg("--definitions")
        .env_clear()
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut dicho = String::new();
    hijo.stdout
        .take()
        .unwrap()
        .read_to_string(&mut dicho)
        .unwrap();
    assert_eq!(dicho, "defs");
    assert!(hijo.wait().unwrap().success());
}
