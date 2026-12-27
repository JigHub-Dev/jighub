//! El texto de una respuesta, escrito una sola vez: el mismo sirve para medirla, para su huella (`ETag`) y para enviarla.
//!
//! Sale letra por letra igual que con `Value::to_string`. Un contenido en base64 no lleva nada que escapar, así que se
//! mira de una pasada y se copia entero.
//!
//! Los contenidos que baja un clon (`trunk_blobs`) salen comprimidos con zstd si quien pregunta dice que sabe leerlo
//! (`Accept-Encoding: zstd`). Se comprimen según se escriben: el texto entero no llega a estar en memoria. Los topes y
//! lo que se cobra van por el tamaño sin comprimir.

use std::io::{self, Write};
use std::ops::Range;
use std::sync::Arc;

use hyper::Response;
use hyper::header::{self, HeaderMap, HeaderValue};
use serde_json::Value;

use super::http::{Body, json_reply};
use super::jwt;

/// El más rápido: comprime a unos 500 MB por segundo y quita dos tercios de lo que viaja.
const ZSTD_LEVEL: i32 = 1;

/// Lo que ocupa una respuesta sin comprimir, apuntado en ella.
#[derive(Clone, Copy)]
struct Raw(u64);

/// Lo que pesa `reply` para los cubos de lecturas, en bytes sin comprimir.
pub(super) fn raw_len(reply: &Response<Body>) -> u64 {
    use hyper::body::Body as _;
    let sent = || reply.body().size_hint().exact().unwrap_or(0);
    reply.extensions().get::<Raw>().map_or_else(sent, |r| r.0)
}

/// El texto de `response`, la respuesta a `op`, comprimido si toca. La devuelve para seguir leyéndola.
pub(super) async fn written(op: &str, asked: &HeaderMap, response: Value) -> (Written, Arc<Value>) {
    let response = Arc::new(response);
    if op == "trunk_blobs" && response["ok"] == true && reads_zstd(asked) {
        let whole = Arc::clone(&response);
        // Tarda más que escribirlo: fuera de los hilos que atienden las conexiones.
        let packed = tokio::task::spawn_blocking(move || Written::zstd(&whole)).await;
        if let Ok(Ok(packed)) = packed {
            return (packed, response);
        }
    }
    (Written::of(&response), response)
}

/// Si la petición acepta zstd por su nombre y no con peso cero.
fn reads_zstd(asked: &HeaderMap) -> bool {
    asked
        .get_all(header::ACCEPT_ENCODING)
        .iter()
        .filter_map(|v| v.to_str().ok())
        .flat_map(|v| v.split(','))
        .any(|one| {
            let mut parts = one.split(';').map(str::trim);
            parts.next().is_some_and(|n| n.eq_ignore_ascii_case("zstd"))
                && !parts.any(|p| {
                    p.strip_prefix("q=")
                        .is_some_and(|q| q.parse::<f32>().is_ok_and(|q| q <= 0.0))
                })
        })
}

/// Cuenta lo que pasa hacia `to`.
struct Counted<W> {
    to: W,
    bytes: usize,
}

impl<W: Write> Write for Counted<W> {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        let n = self.to.write(buf)?;
        self.bytes += n;
        Ok(n)
    }

    fn flush(&mut self) -> io::Result<()> {
        self.to.flush()
    }
}

pub(super) struct Written {
    bytes: Vec<u8>,
    /// Dónde está `result` dentro de `bytes`.
    result: Range<usize>,
    /// Lo que ocupa sin comprimir.
    raw: usize,
    zstd: bool,
}

impl Written {
    pub(super) fn of(response: &Value) -> Written {
        const FITS: &str = "an answer fits in memory";
        let mut bytes = Vec::with_capacity(size(response));
        let mut result = 0..0;
        match response {
            Value::Object(map) => {
                bytes.push(b'{');
                for (i, (key, value)) in map.iter().enumerate() {
                    if i > 0 {
                        bytes.push(b',');
                    }
                    text(&mut bytes, key).expect(FITS);
                    bytes.push(b':');
                    let from = bytes.len();
                    write(&mut bytes, value).expect(FITS);
                    if key == "result" {
                        result = from..bytes.len();
                    }
                }
                bytes.push(b'}');
            }
            other => write(&mut bytes, other).expect(FITS),
        }
        Written {
            raw: bytes.len(),
            bytes,
            result,
            zstd: false,
        }
    }

    fn zstd(response: &Value) -> io::Result<Written> {
        let packed = Vec::with_capacity(size(response) / 3);
        let mut out = Counted {
            to: zstd::Encoder::new(packed, ZSTD_LEVEL)?,
            bytes: 0,
        };
        write(&mut out, response)?;
        Ok(Written {
            raw: out.bytes,
            bytes: out.to.finish()?,
            result: 0..0,
            zstd: true,
        })
    }

    /// Lo que ocupa sin comprimir.
    pub(super) fn len(&self) -> usize {
        self.raw
    }

    /// El `ETag` de lo que se pidió: la huella de `result`, sin el `id` de la petición. Lo que se comprime no lleva.
    pub(super) fn etag(&self) -> String {
        let hash = jwt::sha256(&self.bytes[self.result.clone()]);
        let hex: String = hash.iter().take(16).map(|b| format!("{b:02x}")).collect();
        format!("\"{hex}\"")
    }

    /// La respuesta, con el cuerpo que `body` hace de los bytes que viajan.
    pub(super) fn into_reply(
        self,
        status: u16,
        body: impl FnOnce(Vec<u8>) -> Body,
    ) -> Response<Body> {
        let mut reply = json_reply(status, &Value::Null);
        reply.extensions_mut().insert(Raw(self.raw as u64));
        if self.zstd {
            let headers = reply.headers_mut();
            headers.insert(header::CONTENT_ENCODING, HeaderValue::from_static("zstd"));
            headers.insert(header::VARY, HeaderValue::from_static("accept-encoding"));
        }
        *reply.body_mut() = body(self.bytes);
        reply
    }
}

/// Lo que ocupará, poco más o menos: evita copiar una respuesta grande cada vez que crece.
fn size(value: &Value) -> usize {
    match value {
        Value::String(s) => s.len() + 3,
        Value::Array(items) => 2 + items.iter().map(size).sum::<usize>(),
        Value::Object(map) => {
            2 + map
                .iter()
                .map(|(k, v)| k.len() + 4 + size(v))
                .sum::<usize>()
        }
        _ => 8,
    }
}

fn write<W: Write>(out: &mut W, value: &Value) -> io::Result<()> {
    match value {
        Value::String(s) => text(out, s),
        Value::Array(items) => {
            out.write_all(b"[")?;
            for (i, item) in items.iter().enumerate() {
                if i > 0 {
                    out.write_all(b",")?;
                }
                write(out, item)?;
            }
            out.write_all(b"]")
        }
        Value::Object(map) => {
            out.write_all(b"{")?;
            for (i, (key, value)) in map.iter().enumerate() {
                if i > 0 {
                    out.write_all(b",")?;
                }
                text(out, key)?;
                out.write_all(b":")?;
                write(out, value)?;
            }
            out.write_all(b"}")
        }
        other => Ok(serde_json::to_writer(out, other)?),
    }
}

fn text<W: Write>(out: &mut W, s: &str) -> io::Result<()> {
    if plain(s.as_bytes()) {
        out.write_all(b"\"")?;
        out.write_all(s.as_bytes())?;
        out.write_all(b"\"")
    } else {
        Ok(serde_json::to_writer(out, s)?)
    }
}

/// Si no hay nada que escapar. Por trozos sin salidas dentro, para que el compilador mire muchos bytes a la vez.
fn plain(bytes: &[u8]) -> bool {
    bytes.chunks(64).all(|chunk| {
        let found = chunk.iter().fold(0u8, |found, &b| {
            found | u8::from(b < 0x20) | u8::from(b == b'"') | u8::from(b == b'\\')
        });
        found == 0
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn it_reads_as_the_library_writes_it() {
        // Cada letra que se escapa, sola y al final de un trozo largo; y los demás tipos.
        let mut texts: Vec<String> = (0u8..=0x7f).map(|b| char::from(b).to_string()).collect();
        for at in [0, 63, 64, 65, 200] {
            for c in ['"', '\\', '\n', '\u{1f}', '\u{7f}', 'ñ', '\u{2028}'] {
                let mut long = "A".repeat(201);
                long.replace_range(at..=at, &c.to_string());
                texts.push(long);
            }
        }
        let keys: serde_json::Map<String, Value> =
            texts.iter().map(|t| (t.clone(), json!(t))).collect();
        for value in [
            json!({"id": "r\"1", "ok": true, "result": {"a": [1, -2, 0.5, 1e300, u64::MAX, null, false, [], {}],
                "texts": texts, "keys": keys}}),
            json!({"ok": false, "error": {"code": "NotFound"}}),
            json!(null),
            json!([]),
        ] {
            assert_eq!(
                String::from_utf8(Written::of(&value).bytes).unwrap(),
                value.to_string()
            );
        }
    }

    #[test]
    fn zstd_goes_only_to_who_names_it() {
        let reads = |values: &[&str]| {
            let mut asked = HeaderMap::new();
            for v in values {
                asked.append(header::ACCEPT_ENCODING, v.parse().unwrap());
            }
            reads_zstd(&asked)
        };
        assert!(reads(&["zstd"]) && reads(&["gzip, ZSTD ; q=0.5"]) && reads(&["br", "zstd"]));
        assert!(!reads(&[]) && !reads(&["*"]) && !reads(&["gzip, zstdx"]));
        assert!(!reads(&["zstd;q=0"]) && !reads(&["zstd; q=0.000"]));
    }

    #[test]
    fn the_tag_is_of_the_result_and_not_of_the_request() {
        let answer = |id: &str, data: &str| {
            Written::of(&json!({"id": id, "ok": true, "result": {"data": data}, "z": 1}))
        };
        let hash = jwt::sha256(json!({"data": "x"}).to_string().as_bytes());
        let hex: String = hash[..16].iter().map(|b| format!("{b:02x}")).collect();
        assert_eq!(answer("1", "x").etag(), format!("\"{hex}\""));
        assert_eq!(answer("1", "x").etag(), answer("2", "x").etag());
        assert_ne!(answer("1", "x").etag(), answer("1", "y").etag());
    }
}
