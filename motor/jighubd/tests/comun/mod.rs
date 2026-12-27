//! Lo que comparten las pruebas por red: un emisor de tokens, un `jighubd` con su oyente HTTP y un cliente mínimo.

// Cada archivo de pruebas usa una parte.
#![allow(dead_code)]

use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use jighubd::{Ajustes, Buscador, Server, abrir, servir_red};
use ring::signature::{Ed25519KeyPair, KeyPair};
use serde_json::{Value, json};
use tempfile::TempDir;

const ISS: &str = "https://emisor.test";
const AUD: &str = "https://motor.test";

pub fn ahora() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap()
        .as_secs()
}

fn unico() -> u64 {
    static N: AtomicU64 = AtomicU64::new(0);
    N.fetch_add(1, Ordering::SeqCst)
}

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

/// El hogar de un `jighubd` de prueba y el emisor en que confía.
pub struct Casa {
    pub home: TempDir,
    work: TempDir,
    emisor: Ed25519KeyPair,
}

impl Casa {
    /// `net` son líneas de más para `[net]`. Los topes de ritmo van altos: aquí no se prueban.
    pub fn nueva(net: &str) -> Casa {
        Casa::con(net, "")
    }

    /// Con líneas de más para `[net.limits]`.
    pub fn con_topes(topes: &str) -> Casa {
        Casa::con("", topes)
    }

    fn con(net: &str, topes: &str) -> Casa {
        let home = tempfile::tempdir().unwrap();
        let work = tempfile::tempdir().unwrap();
        let azar = ring::rand::SystemRandom::new();
        let pkcs8 = Ed25519KeyPair::generate_pkcs8(&azar).unwrap();
        let emisor = Ed25519KeyPair::from_pkcs8(pkcs8.as_ref()).unwrap();
        let jwks = home.path().join("jwks.json");
        std::fs::write(
            &jwks,
            json!({"keys": [{"kty": "OKP", "crv": "Ed25519", "kid": "k1", "alg": "Ed25519",
                             "x": b64(emisor.public_key().as_ref())}]})
            .to_string(),
        )
        .unwrap();
        std::fs::write(
            home.path().join("jigd.toml"),
            format!(
                "[net]\nlisten_http = \"127.0.0.1:0\"\npublic_url = \"{AUD}\"\n{net}\n\
                 [net.limits]\nread_units_per_min = 1000000\nper_ip_outsider_units = 1000000\n{topes}\n\
                 [public]\nrate_per_min = 1000000\nburst = 1000000\n\
                 [auth.issuers.prueba]\niss = \"{ISS}\"\naudience = \"{AUD}\"\njwks = \"file://{}\"\ndpop = \"off\"\n",
                jwks.display()
            ),
        )
        .unwrap();
        Casa { home, work, emisor }
    }

    pub fn abrir(&self) -> Arc<Server> {
        abrir(&Ajustes::new(
            self.home.path().to_path_buf(),
            self.work.path().to_path_buf(),
        ))
        .unwrap()
    }

    pub fn servir(&self, server: &Arc<Server>) -> SocketAddr {
        self.servir_con(server, None)
    }

    pub fn servir_con(
        &self,
        server: &Arc<Server>,
        buscador: Option<Arc<dyn Buscador>>,
    ) -> SocketAddr {
        let (_, red) = servir_red(server, self.home.path(), None, buscador)
            .unwrap()
            .unwrap();
        red.unwrap()
    }

    pub fn token_de(&self, sub: &str, scope: &str, iat: u64) -> String {
        self.firmar(sub, scope, iat, json!({}))
    }

    /// Como [`Casa::token`], con las reclamaciones de `mas`.
    pub fn token_con(&self, sub: &str, scope: &str, mas: Value) -> String {
        self.firmar(sub, scope, ahora() - 5, mas)
    }

    fn firmar(&self, sub: &str, scope: &str, iat: u64, mas: Value) -> String {
        let cabeza = json!({"alg": "Ed25519", "typ": "at+jwt", "kid": "k1"});
        let mut cuerpo = json!({"iss": ISS, "aud": AUD, "sub": sub, "client_id": "prueba",
                                "jti": format!("{sub}-{}", unico()), "iat": iat, "exp": iat + 300, "scope": scope});
        for (clave, valor) in mas.as_object().unwrap() {
            cuerpo[clave] = valor.clone();
        }
        let firmado = format!(
            "{}.{}",
            b64(cabeza.to_string().as_bytes()),
            b64(cuerpo.to_string().as_bytes())
        );
        let firma = self.emisor.sign(firmado.as_bytes());
        format!("{firmado}.{}", b64(firma.as_ref()))
    }

    pub fn token(&self, sub: &str, scope: &str) -> String {
        self.token_de(sub, scope, ahora() - 5)
    }
}

/// Una operación por el socket local, que tiene que salir bien.
pub fn local(server: &Arc<Server>, op: &str, args: Value) -> Value {
    let id = format!("local-{}", unico());
    let r = server.handle_value(json!({"id": id, "op": op, "args": args}));
    assert_eq!(r["ok"], true, "{op}: {r}");
    r
}

pub fn crear(server: &Arc<Server>, proyecto: &str) {
    local(
        server,
        "project_create",
        json!({"project": proyecto, "files": [{"path": "a.txt", "content": "uno\n"}]}),
    );
}

pub fn publico(server: &Arc<Server>, proyecto: &str, publico: bool) {
    local(
        server,
        "project_access",
        json!({"project": proyecto, "public": publico}),
    );
}

pub fn entrar(server: &Arc<Server>, proyecto: &str, ruta: &str) {
    local(
        server,
        "land",
        json!({"project": proyecto, "agent": "a", "motive": format!("cambio de {proyecto}"),
               "files": [{"path": ruta, "content": "dos\n"}]}),
    );
}

/// Lo que se ve de una respuesta: estado, las cabeceras (menos la fecha) y el cuerpo.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Respuesta {
    pub estado: u16,
    pub cabeceras: Vec<String>,
    pub cuerpo: String,
}

fn escribir(
    red: SocketAddr,
    metodo: &str,
    ruta: &str,
    token: Option<&str>,
    cuerpo: &str,
) -> TcpStream {
    let mut conexion = TcpStream::connect(red).unwrap();
    conexion
        .set_read_timeout(Some(Duration::from_secs(20)))
        .unwrap();
    let cuenta = token.map_or(String::new(), |t| format!("authorization: Bearer {t}\r\n"));
    write!(
        conexion,
        "{metodo} {ruta} HTTP/1.1\r\nhost: motor.test\r\n{cuenta}content-type: application/json\r\n\
         content-length: {}\r\nconnection: close\r\n\r\n{cuerpo}",
        cuerpo.len()
    )
    .unwrap();
    conexion
}

fn partir(texto: &str) -> Respuesta {
    let (cabeza, cuerpo) = texto.split_once("\r\n\r\n").unwrap_or((texto, ""));
    let estado = cabeza.split(' ').nth(1).unwrap().parse().unwrap();
    let mut cabeceras: Vec<String> = cabeza
        .lines()
        .skip(1)
        .filter(|l| !l.to_ascii_lowercase().starts_with("date:"))
        .map(str::to_string)
        .collect();
    cabeceras.sort();
    Respuesta {
        estado,
        cabeceras,
        cuerpo: cuerpo.to_string(),
    }
}

fn leer(mut conexion: TcpStream) -> Respuesta {
    let mut texto = Vec::new();
    // Quien rechaza sin leer todo el cuerpo corta la conexión detrás de la respuesta.
    if let Err(e) = conexion.read_to_end(&mut texto) {
        assert!(!texto.is_empty(), "sin respuesta: {e}");
    }
    partir(&String::from_utf8_lossy(&texto))
}

/// `POST /v1/<op>` con `{"id", "op", "args"}`.
pub fn post(red: SocketAddr, op: &str, args: Value, token: Option<&str>) -> Respuesta {
    post_con(red, op, args, json!({}), token)
}

/// [`post`] con más claves al lado de `args`, como las que el servidor escribe para sí.
pub fn post_con(
    red: SocketAddr,
    op: &str,
    args: Value,
    mas: Value,
    token: Option<&str>,
) -> Respuesta {
    let id = format!("red-{:06}", unico());
    let mut cuerpo = json!({"id": id, "op": op, "args": args});
    for (clave, valor) in mas.as_object().unwrap() {
        cuerpo[clave] = valor.clone();
    }
    let cuerpo = cuerpo.to_string();
    let mut r = leer(escribir(red, "POST", &format!("/v1/{op}"), token, &cuerpo));
    r.cuerpo = r.cuerpo.replace(&id, "ID");
    r
}

pub fn get(red: SocketAddr, ruta: &str, token: Option<&str>) -> Respuesta {
    leer(escribir(red, "GET", ruta, token, ""))
}

/// Un flujo de avisos abierto.
pub struct Flujo {
    conexion: TcpStream,
    pub visto: String,
    pub cerrado: bool,
}

impl Flujo {
    /// Abre `ruta` y espera a la primera trama: desde ahí, lo que pase tiene que llegar.
    pub fn abrir(red: SocketAddr, ruta: &str, token: &str) -> Flujo {
        let conexion = escribir(red, "GET", ruta, Some(token), "");
        let mut flujo = Flujo {
            conexion,
            visto: String::new(),
            cerrado: false,
        };
        assert!(flujo.esperar("retry: "), "{}", flujo.visto);
        assert!(flujo.visto.starts_with("HTTP/1.1 200"), "{}", flujo.visto);
        // El cursor «desde ahora» se toma en cuanto sale la primera trama.
        flujo.durante(Duration::from_millis(300));
        flujo
    }

    fn trozo(&mut self, plazo: Duration) {
        self.conexion.set_read_timeout(Some(plazo)).unwrap();
        let mut bloque = [0u8; 4096];
        match self.conexion.read(&mut bloque) {
            Ok(0) => self.cerrado = true,
            Ok(n) => self.visto.push_str(&String::from_utf8_lossy(&bloque[..n])),
            Err(e)
                if matches!(
                    e.kind(),
                    std::io::ErrorKind::WouldBlock | std::io::ErrorKind::TimedOut
                ) => {}
            Err(_) => self.cerrado = true,
        }
    }

    pub fn durante(&mut self, tiempo: Duration) {
        let fin = Instant::now() + tiempo;
        while !self.cerrado && Instant::now() < fin {
            self.trozo(Duration::from_millis(50));
        }
    }

    /// Lee hasta ver `texto`, o hasta que el flujo se cierre o pasen 10 s.
    pub fn esperar(&mut self, texto: &str) -> bool {
        let fin = Instant::now() + Duration::from_secs(10);
        while !self.visto.contains(texto) && !self.cerrado && Instant::now() < fin {
            self.trozo(Duration::from_millis(50));
        }
        self.visto.contains(texto)
    }
}
