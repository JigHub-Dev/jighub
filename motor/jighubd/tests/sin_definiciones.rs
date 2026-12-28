//! Sin el proceso que saca las definiciones, el texto se indexa y se busca igual.

mod comun;

use std::time::{Duration, Instant};

use comun::{Casa, crear, local};
use find_engine::{Program, run_apart};
use jig_server::Leave;
use jighubd::Buscador;
use jighubd::buscador::Indices;
use serde_json::json;

#[test]
fn el_texto_se_indexa_y_se_busca_igual() {
    run_apart(Program {
        path: "/no/existe/jighubd".into(),
        args: Vec::new(),
    });
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let indices = Indices::nuevo(casa.home.path());
    // Con cada cambio, no solo la primera vez.
    for vuelta in 1..=2 {
        local(
            &server,
            "land",
            json!({"project": "demo", "agent": "a", "motive": "cambio",
                   "files": [{"path": format!("{vuelta}.rs"), "content": format!("fn aguja{vuelta}() {{}}\n")}]}),
        );
        let tronco = server.project("demo").unwrap();
        indices.cambio(&tronco);
        let fin = Instant::now() + Duration::from_secs(60);
        while indices.estado().ocupado {
            assert!(Instant::now() < fin, "no llegó el índice");
            std::thread::sleep(Duration::from_millis(20));
        }
        let pedir = |args| indices.buscar(&tronco, &args, &Leave::default());
        let r = pedir(json!({"query": format!("aguja{vuelta}")})).unwrap();
        assert_eq!(r["indexed"], true, "{r}");
        assert_eq!(r["files"].as_array().unwrap().len(), 1, "{r}");
        // No es lo mismo que no haberlas.
        assert!(pedir(json!({"query": "aguja", "kind": "definitions"})).is_err());
    }
    assert_eq!(indices.estado().fallidas, 0);
    server.shutdown();
}
