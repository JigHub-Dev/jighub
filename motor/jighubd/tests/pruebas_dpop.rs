//! `dpop_proofs` de una excepción `[[net.limits.identity]]`: su persona no tiene más que ese número de pruebas DPoP
//! vivas; las demás siguen con el tope común.

mod comun;

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::time::Duration;

use comun::{Casa, ahora, crear};
use ring::digest::{SHA256, digest};
use ring::signature::{Ed25519KeyPair, KeyPair};
use serde_json::{Value, json};

fn b64(datos: &[u8]) -> String {
    const LETRAS: &[u8] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
    let mut texto = String::new();
    for trozo in datos.chunks(3) {
        let mut n = 0u32;
        for i in 0..3 {
            n = n << 8 | u32::from(*trozo.get(i).unwrap_or(&0));
        }
        for i in 0..=trozo.len() {
            texto.push(char::from(LETRAS[(n >> (18 - 6 * i)) as usize & 63]));
        }
    }
    texto
}

/// La clave DPoP de un cliente y el token atado a ella.
struct Cliente {
    clave: Ed25519KeyPair,
    token: String,
}

impl Cliente {
    fn nuevo(casa: &Casa, sub: &str) -> Cliente {
        let azar = ring::rand::SystemRandom::new();
        let pkcs8 = Ed25519KeyPair::generate_pkcs8(&azar).unwrap();
        let clave = Ed25519KeyPair::from_pkcs8(pkcs8.as_ref()).unwrap();
        let x = b64(clave.public_key().as_ref());
        let canonica = format!(r#"{{"crv":"Ed25519","kty":"OKP","x":"{x}"}}"#);
        let jkt = b64(digest(&SHA256, canonica.as_bytes()).as_ref());
        let token = casa.token_con(sub, "project:demo:read", json!({"cnf": {"jkt": jkt}}));
        Cliente { clave, token }
    }

    /// Un `log` con su prueba, distinta cada vez (`n`).
    fn log(&self, red: SocketAddr, n: usize) -> (u16, String) {
        let jwk =
            json!({"kty": "OKP", "crv": "Ed25519", "x": b64(self.clave.public_key().as_ref())});
        let cabeza = json!({"typ": "dpop+jwt", "alg": "Ed25519", "jwk": jwk});
        let ath = b64(digest(&SHA256, self.token.as_bytes()).as_ref());
        let jti = format!("{}-{n}", &ath[..16]);
        let datos = json!({"jti": jti, "htm": "POST", "htu": "https://motor.test/v1/log",
                           "iat": ahora(), "ath": ath});
        let firmado = format!(
            "{}.{}",
            b64(cabeza.to_string().as_bytes()),
            b64(datos.to_string().as_bytes())
        );
        let firma = self.clave.sign(firmado.as_bytes());
        let prueba = format!("{firmado}.{}", b64(firma.as_ref()));
        let cuerpo = json!({"id": jti, "op": "log", "args": {"project": "demo"}}).to_string();
        let mut conexion = TcpStream::connect(red).unwrap();
        conexion
            .set_read_timeout(Some(Duration::from_secs(20)))
            .unwrap();
        write!(
            conexion,
            "POST /v1/log HTTP/1.1\r\nhost: motor.test\r\nauthorization: DPoP {}\r\ndpop: {prueba}\r\n\
             content-type: application/json\r\ncontent-length: {}\r\nconnection: close\r\n\r\n{cuerpo}",
            self.token,
            cuerpo.len()
        )
        .unwrap();
        let mut texto = String::new();
        conexion.read_to_string(&mut texto).unwrap();
        let estado = texto.split(' ').nth(1).unwrap().parse().unwrap();
        (estado, texto)
    }
}

#[test]
fn una_excepcion_no_pasa_de_sus_pruebas() {
    let casa = Casa::con_topes(
        "[[net.limits.identity]]\nissuer = \"https://emisor.test\"\nclient_id = \"prueba\"\nsub = \"web\"\n\
         dpop_proofs = 3",
    );
    let archivo = casa.home.path().join("jigd.toml");
    let texto = std::fs::read_to_string(&archivo).unwrap();
    let exigida = texto.replace("dpop = \"off\"", "dpop = \"required\"");
    assert_ne!(texto, exigida);
    std::fs::write(&archivo, exigida).unwrap();
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);

    for (sub, pasan) in [("web", 3), ("agente", 5)] {
        let cliente = Cliente::nuevo(&casa, sub);
        let respuestas: Vec<(u16, String)> = (0..5).map(|n| cliente.log(red, n)).collect();
        let buenas = respuestas.iter().filter(|(e, _)| *e == 200).count();
        assert_eq!(buenas, pasan, "{sub}: {respuestas:?}");
        for (estado, texto) in respuestas.iter().filter(|(e, _)| *e != 200) {
            assert_eq!(*estado, 429, "{texto}");
            let cuerpo = texto.split_once("\r\n\r\n").map_or("", |(_, c)| c);
            let v: Value = serde_json::from_str(cuerpo).unwrap_or(Value::Null);
            assert_eq!(v["error"]["details"]["reason"], "dpop_proofs", "{texto}");
        }
    }
    server.shutdown();
}
