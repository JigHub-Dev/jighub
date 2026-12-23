//! Subir una historia a un proyecto que aún no existe (`new`) lo crea: por la red pide el alcance de crear.

mod comun;

use comun::{Casa, crear, post};
use serde_json::{Value, json};

#[test]
fn subir_una_historia_nueva_pide_create() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);
    let entra = casa.token("entra", "project:nuevo:land project:nuevo:read");
    let crea = casa.token("crea", "project:nuevo:create");
    for op in [
        "history_missing",
        "history_put",
        "history_pack",
        "history_apply",
    ] {
        let pedir = |token: &str, nuevo: bool| {
            let args = json!({"project": "nuevo", "new": nuevo});
            let r = post(red, op, args, Some(token));
            let v: Value = serde_json::from_str(&r.cuerpo).unwrap();
            (r.estado, v["error"]["details"]["needed"].clone())
        };
        // Sin `new` basta entrar; con `new`, no.
        let (_, falta) = pedir(&entra, false);
        assert_eq!(falta, Value::Null, "{op}");
        assert_eq!(
            pedir(&entra, true),
            (403, json!("project:nuevo:create")),
            "{op}"
        );
        let (_, falta) = pedir(&crea, true);
        assert_eq!(falta, Value::Null, "{op}");
    }
    server.shutdown();
}
