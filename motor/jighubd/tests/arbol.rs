//! `tree_files` da a cada quien lo mismo que `tree` carpeta por carpeta, y nada más.

mod comun;

use std::net::SocketAddr;

use comun::{Casa, crear, local, post, publico};
use serde_json::{Value, json};

fn resultado(red: SocketAddr, op: &str, args: Value, token: Option<&str>) -> Value {
    let r = post(red, op, args, token);
    assert_eq!(r.estado, 200, "{op}: {}", r.cuerpo);
    serde_json::from_str::<Value>(&r.cuerpo).unwrap()["result"].take()
}

/// `[ruta, huella, tamaño, último cambio]` de cada archivo, bajando carpeta por carpeta.
fn por_carpetas(red: SocketAddr, token: Option<&str>) -> Vec<Value> {
    let (mut pendientes, mut archivos) = (vec![String::new()], Vec::new());
    while let Some(carpeta) = pendientes.pop() {
        let args = json!({"project": "demo", "path": carpeta});
        let arbol = resultado(red, "tree", args, token);
        for e in arbol["entries"].as_array().unwrap() {
            match e["kind"].as_str().unwrap() {
                "dir" => pendientes.push(e["path"].as_str().unwrap().to_string()),
                "file" => archivos.push(json!([e["path"], e["hash"], e["size"], e["last_tx"]])),
                _ => {}
            }
        }
    }
    archivos.sort_by(|a, b| a[0].as_str().cmp(&b[0].as_str()));
    archivos
}

/// Todas las páginas: los archivos y cuántas fueron.
fn por_paginas(red: SocketAddr, token: Option<&str>) -> (Vec<Value>, usize) {
    let (mut archivos, mut paginas) = (Vec::new(), 0);
    let mut args = json!({"project": "demo"});
    loop {
        let mut pagina = resultado(red, "tree_files", args.clone(), token);
        paginas += 1;
        archivos.append(pagina["files"].as_array_mut().unwrap());
        if pagina["next"].is_null() {
            return (archivos, paginas);
        }
        args["cursor"] = pagina["next"].take();
        args["tx"] = pagina["tx"].take();
    }
}

#[test]
fn con_rutas_ocultas_y_sin_permiso_es_como_tree() {
    let casa = Casa::nueva("public_reads = true");
    let server = casa.abrir();
    let red = casa.servir(&server);
    crear(&server, "demo");
    // Más de una página, y toda oculta: no puede notarse en cuántas hay.
    let mut archivos = vec![
        json!({"path": "jig.toml", "content": "[export]\nprivate = [\"oculto/**\"]\n"}),
        json!({"path": "src/a@b/uno.txt", "content": "uno\n"}),
        json!({"path": "src-dos.txt", "content": "dos\n"}),
        json!({"path": "zeta.txt", "content": "zeta\n"}),
    ];
    let largo = "x".repeat(200);
    for i in 0..4000 {
        archivos.push(json!({"path": format!("oculto/{largo}{i}"), "content": "s\n"}));
    }
    let entra = |motivo: &str, rutas: Vec<Value>, cambia: &[&str]| {
        let args = json!({"project": "demo", "agent": "a", "motive": motivo, "files": rutas, "replace": cambia});
        local(&server, "land", args);
    };
    entra("alta", archivos, &[]);
    entra(
        "cambio",
        vec![json!({"path": "src-dos.txt", "content": "tres\n"})],
        &["src-dos.txt"],
    );
    let lee = casa.token("lee", "project:demo:read");
    let ajeno = casa.token("ajeno", "project:otro:read");

    let (suyos, paginas) = por_paginas(red, Some(&lee));
    assert_eq!(suyos, por_carpetas(red, Some(&lee)));
    assert!(paginas > 1 && suyos.len() > 4000, "{paginas}");

    // Privado: quien no tiene permiso recibe lo mismo que con `tree`, también nombrando otro tronco.
    let negativas = |proyecto: &str| {
        for token in [Some(ajeno.as_str()), None] {
            for mas in [json!({}), json!({"tx": 999}), json!({"trunk": "v1"})] {
                let mut args = mas;
                args["project"] = json!(proyecto);
                let arbol = post(red, "tree", args.clone(), token);
                let lista = post(red, "tree_files", args, token);
                assert!(matches!(arbol.estado, 401 | 403), "{}", arbol.cuerpo);
                assert_eq!(lista, arbol);
            }
        }
    };
    negativas("demo");
    negativas("nada");

    publico(&server, "demo", true);
    for token in [Some(ajeno.as_str()), None] {
        let (ven, paginas) = por_paginas(red, token);
        assert_eq!(ven, por_carpetas(red, token));
        assert_eq!((ven.len(), paginas), (5, 1));
        // Una ruta oculta como cursor no falla ni dice si está.
        let args = json!({"project": "demo", "cursor": format!("oculto/{largo}7")});
        let resto = resultado(red, "tree_files", args, token);
        assert_eq!(resto["files"], json!(ven[2..].to_vec()));
    }
    server.shutdown();
}
