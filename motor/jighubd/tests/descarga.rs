//! `[net.limits] send_window_s` y `send_min_kb`: quien no recoge un trozo de `git_bundle` pierde la conexión.

mod comun;

use std::io::{Read, Write};
use std::net::TcpStream;
use std::time::Duration;

use comun::{Casa, local};
use serde_json::json;

/// Palabras al azar, siempre las mismas: comprimen poco y no parecen claves.
fn texto(semilla: u64, largo: usize) -> String {
    let mut x = 0x9e37_79b9_7f4a_7c15u64 ^ semilla;
    let mut t = String::with_capacity(largo);
    while t.len() < largo {
        x ^= x << 13;
        x ^= x >> 7;
        x ^= x << 17;
        for i in 0..8 {
            let c = (x >> (i * 8)) as u8 % 28;
            t.push(match c {
                26 => ' ',
                27 => '\n',
                _ => char::from(b'a' + c),
            });
        }
    }
    t
}

#[test]
fn un_trozo_que_nadie_recoge_corta_la_conexion() {
    // Un mínimo que nada alcanza en un segundo: lo que siga saliendo al cerrar la ventana se corta.
    let casa = Casa::con_topes("send_window_s = 1\nsend_min_kb = 1048576");
    let server = casa.abrir();
    let archivos: Vec<_> = (0..4)
        .map(|n| json!({"path": format!("{n}.txt"), "content": texto(n, 3 << 20)}))
        .collect();
    local(
        &server,
        "project_create",
        json!({"project": "grande", "files": archivos}),
    );
    let red = casa.servir(&server);
    let token = casa.token("ana", "project:grande:read");

    let cuerpo =
        json!({"id": "descarga-1", "op": "git_bundle", "args": {"project": "grande"}}).to_string();
    let mut conexion = TcpStream::connect(red).unwrap();
    conexion
        .set_read_timeout(Some(Duration::from_secs(60)))
        .unwrap();
    write!(
        conexion,
        "POST /v1/git_bundle HTTP/1.1\r\nhost: motor.test\r\nauthorization: Bearer {token}\r\n\
         content-type: application/json\r\ncontent-length: {}\r\nconnection: close\r\n\r\n{cuerpo}",
        cuerpo.len()
    )
    .unwrap();
    // El principio dice cuánto va a llegar; el resto se deja sin recoger.
    let mut principio = [0u8; 1024];
    conexion.read_exact(&mut principio).unwrap();
    let principio = String::from_utf8_lossy(&principio).into_owned();
    assert!(principio.starts_with("HTTP/1.1 200"), "{principio}");
    let (cabeza, _) = principio.split_once("\r\n\r\n").unwrap();
    let anunciado: usize = cabeza
        .lines()
        .find_map(|l| {
            l.to_ascii_lowercase()
                .strip_prefix("content-length: ")
                .map(|n| n.trim().parse().unwrap())
        })
        .unwrap();
    assert!(anunciado > 5 << 20, "{anunciado}");
    std::thread::sleep(Duration::from_secs(8));

    let mut resto = Vec::new();
    // El corte puede llegar como fin de la conexión o como error.
    let _ = conexion.read_to_end(&mut resto);
    let recibido = principio.len() - cabeza.len() - 4 + resto.len();
    assert!(recibido < anunciado, "{recibido} de {anunciado}");
    server.shutdown();
}
