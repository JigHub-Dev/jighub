//! El enganche del buscador: quién puede preguntar, qué tronco le llega y de qué se le avisa.

mod comun;

use std::sync::mpsc::{Receiver, Sender, channel};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use comun::{Casa, crear, entrar, local, post, publico};
use jig_server::{Leave, Project};
use jig_types::JigError;
use jighubd::Buscador;
use serde_json::{Value, json};

/// Apunta lo que le cuentan y responde con el tronco en el que le mandan buscar.
struct Apunta(Mutex<Sender<String>>);

impl Apunta {
    fn nuevo() -> (Arc<Apunta>, Receiver<String>) {
        let (tx, rx) = channel();
        (Arc::new(Apunta(Mutex::new(tx))), rx)
    }

    fn di(&self, que: String) {
        self.0.lock().unwrap().send(que).unwrap();
    }
}

impl Buscador for Apunta {
    fn cambio(&self, tronco: &Arc<Project>) {
        self.di(format!("{} {}", tronco.name, tronco.tip()));
    }

    fn repasar(&self, troncos: &[Arc<Project>]) {
        let nombres: Vec<&str> = troncos.iter().map(|t| t.name.as_str()).collect();
        self.di(format!("todo: {}", nombres.join(",")));
    }

    fn buscar(&self, tronco: &Arc<Project>, args: &Value, _: &Leave) -> Result<Value, JigError> {
        Ok(json!({"en": tronco.name, "texto": args["query"]}))
    }
}

fn oye(rx: &Receiver<String>) -> String {
    rx.recv_timeout(Duration::from_secs(10)).unwrap()
}

#[test]
fn solo_busca_quien_lee_el_codigo() {
    let casa = Casa::nueva("public_reads = true");
    let server = casa.abrir();
    for proyecto in ["demo", "otro"] {
        crear(&server, proyecto);
    }
    publico(&server, "otro", true);
    let (buscador, _rx) = Apunta::nuevo();
    let red = casa.servir_con(&server, Some(buscador));
    let lee = casa.token("lee", "project:demo:read");
    let busca = |proyecto: &str, token: Option<&str>| {
        post(
            red,
            "code_search",
            json!({"project": proyecto, "query": "uno"}),
            token,
        )
    };
    let r = busca("demo", Some(&lee));
    assert_eq!(r.estado, 200, "{}", r.cuerpo);
    let r: Value = serde_json::from_str(&r.cuerpo).unwrap();
    assert_eq!(r["result"], json!({"en": "demo", "texto": "uno"}));
    // Como `cat` de un proyecto que no se puede leer, y uno que no existe se niega igual.
    let ajeno = busca("otro", Some(&casa.token("lee2", "project:nada:read")));
    let inventado = busca("inventado", Some(&lee));
    assert_eq!((ajeno.estado, inventado.estado), (403, 403));
    assert_eq!(busca("demo", None).estado, 401);
    // Sin proyecto no se busca en todos.
    let todo = casa.token("todo", "all:read");
    let r = post(red, "code_search", json!({"query": "uno"}), Some(&todo));
    assert_eq!(r.estado, 400, "{}", r.cuerpo);
    server.shutdown();
}

#[test]
fn se_le_avisa_de_lo_que_entra_y_de_lo_que_se_borra() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let (buscador, rx) = Apunta::nuevo();
    casa.servir_con(&server, Some(buscador));
    assert_eq!(oye(&rx), "todo: demo");
    // Lo que no mueve la punta no se cuenta: el siguiente aviso es el del cambio.
    local(
        &server,
        "note",
        json!({"project": "demo", "tx": 1, "agent": "a", "text": "hola"}),
    );
    entrar(&server, "demo", "b.txt");
    assert_eq!(oye(&rx), "demo @2");
    local(
        &server,
        "project_delete",
        json!({"project": "demo", "confirm": "demo"}),
    );
    assert_eq!(oye(&rx), "todo: ");
    server.shutdown();
}
