//! Los contenidos de un clon (`trunk_blobs`) viajan con zstd solo si quien pregunta lo pide, y dicen lo mismo.

mod comun;

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::time::Duration;

use comun::{Casa, local, publico};
use serde_json::{Value, json};

/// La cabeza de la respuesta y el cuerpo tal como viaja. El `id` es siempre el mismo: es parte del cuerpo.
fn pedir(
    red: SocketAddr,
    op: &str,
    args: &Value,
    token: Option<&str>,
    acepta: Option<&str>,
) -> (String, Vec<u8>) {
    let cuerpo = json!({"id": "clon-1", "op": op, "args": args}).to_string();
    let cuenta = token.map_or(String::new(), |t| format!("authorization: Bearer {t}\r\n"));
    let acepta = acepta.map_or(String::new(), |a| format!("accept-encoding: {a}\r\n"));
    let mut conexion = TcpStream::connect(red).unwrap();
    conexion
        .set_read_timeout(Some(Duration::from_secs(20)))
        .unwrap();
    write!(
        conexion,
        "POST /v1/{op} HTTP/1.1\r\nhost: motor.test\r\n{cuenta}{acepta}content-type: application/json\r\n\
         content-length: {}\r\nconnection: close\r\n\r\n{cuerpo}",
        cuerpo.len()
    )
    .unwrap();
    let mut todo = Vec::new();
    conexion.read_to_end(&mut todo).unwrap();
    let corte = todo.windows(4).position(|w| w == b"\r\n\r\n").unwrap();
    let cabeza = String::from_utf8(todo[..corte].to_vec()).unwrap();
    (cabeza.to_ascii_lowercase(), todo[corte + 4..].to_vec())
}

fn comprimida(cabeza: &str) -> bool {
    cabeza.contains("\r\ncontent-encoding: zstd")
}

/// Un proyecto público con dos archivos, y lo que hay que pedir para bajarlos.
fn proyecto(server: &std::sync::Arc<jighubd::Server>) -> Value {
    let texto = "una línea que se repite, con \"comillas\" y \\\n".repeat(4000);
    local(
        server,
        "project_create",
        json!({"project": "demo", "files": [
            {"path": "a.txt", "content": texto}, {"path": "b.txt", "content": "dos\n"}]}),
    );
    publico(server, "demo", true);
    let huella = |ruta: &str| {
        let r = local(
            server,
            "cat",
            json!({"project": "demo", "tx": 1, "path": ruta}),
        );
        r["result"]["hash"].clone()
    };
    json!({"project": "demo", "tx": 1, "hashes": [huella("a.txt"), huella("b.txt")]})
}

#[test]
fn llega_lo_mismo_con_y_sin_comprimir() {
    let casa = Casa::nueva("public_reads = true");
    let server = casa.abrir();
    let args = proyecto(&server);
    let red = casa.servir(&server);
    let ana = casa.token("ana", "project:demo:read");

    for token in [Some(ana.as_str()), None] {
        let (cabeza, normal) = pedir(red, "trunk_blobs", &args, token, None);
        assert!(cabeza.starts_with("http/1.1 200"), "{cabeza}");
        assert!(!comprimida(&cabeza), "{cabeza}");
        let v: Value = serde_json::from_slice(&normal).unwrap();
        assert_eq!(v["result"]["blobs"].as_array().unwrap().len(), 2);

        let (cabeza, corta) = pedir(red, "trunk_blobs", &args, token, Some("gzip, zstd"));
        assert!(cabeza.starts_with("http/1.1 200"), "{cabeza}");
        assert!(comprimida(&cabeza), "{cabeza}");
        assert!(
            corta.len() * 3 < normal.len(),
            "{} de {}",
            corta.len(),
            normal.len()
        );
        assert!(zstd::decode_all(&corta[..]).unwrap() == normal);

        // Lo demás no se comprime, ni un rechazo.
        let cat = json!({"project": "demo", "tx": 1, "path": "a.txt", "content": true});
        let falta = json!({"project": "demo", "tx": 1, "hashes": ["0".repeat(64)]});
        for (op, args) in [("cat", &cat), ("trunk_blobs", &falta)] {
            let (cabeza, cuerpo) = pedir(red, op, args, token, Some("zstd"));
            assert!(!comprimida(&cabeza), "{op}: {cabeza}");
            serde_json::from_slice::<Value>(&cuerpo).unwrap();
        }
    }
    server.shutdown();
}

#[test]
fn el_tope_sin_cuenta_mira_lo_que_ocupa_sin_comprimir() {
    let casa = Casa::nueva("public_reads = true");
    let ajustes = casa.home.path().join("jigd.toml");
    let antes = std::fs::read_to_string(&ajustes).unwrap();
    let con_tope = antes.replace("[public]\n", "[public]\nmax_response_bytes = 65536\n");
    assert_ne!(antes, con_tope);
    std::fs::write(&ajustes, con_tope).unwrap();
    let server = casa.abrir();
    let args = proyecto(&server);
    let red = casa.servir(&server);

    let (cabeza, cuerpo) = pedir(red, "trunk_blobs", &args, None, Some("zstd"));
    assert!(cabeza.starts_with("http/1.1 413"), "{cabeza}");
    let v: Value = serde_json::from_slice(&cuerpo).unwrap();
    assert_eq!(v["error"]["details"]["reason"], "response_too_big");
    // Comprimida cabía de sobra.
    let ana = casa.token("ana", "project:demo:read");
    let (cabeza, corta) = pedir(red, "trunk_blobs", &args, Some(&ana), Some("zstd"));
    assert!(comprimida(&cabeza) && corta.len() < 65536, "{cabeza}");
    server.shutdown();
}
