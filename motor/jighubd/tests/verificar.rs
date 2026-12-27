//! `jig verify` por la red: leer el resultado, pedir una verificación y entregarlo son tres permisos distintos.

mod comun;

use comun::{Casa, crear, post, publico};
use serde_json::json;

#[test]
fn leer_pedir_y_entregar_son_permisos_distintos() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    crear(&server, "otro");
    crear(&server, "abierto");
    publico(&server, "abierto", true);
    let red = casa.servir(&server);

    let lee = casa.token("lee", "project:demo:read");
    let entra = casa.token("entra", "project:demo:read project:demo:land");
    let pide = casa.token(
        "pide",
        "project:demo:read project:demo:land project:demo:verify_now",
    );
    let estado = |op: &str, proyecto: &str, token: Option<&str>| {
        let r = post(red, op, json!({"project": proyecto}), token);
        (r.estado, r.cuerpo)
    };
    let pasa = |op: &str, proyecto: &str, token: &str| {
        let (e, cuerpo) = estado(op, proyecto, Some(token));
        assert_eq!(e, 200, "{op}: {cuerpo}");
    };
    let niega = |op: &str, proyecto: &str, token: Option<&str>| {
        let (e, cuerpo) = estado(op, proyecto, token);
        assert!(
            matches!(e, 401 | 403 | 404),
            "{op} en {proyecto}: {e} {cuerpo}"
        );
    };

    for op in ["verify_status", "runs"] {
        pasa(op, "demo", &lee);
        niega(op, "demo", None);
        niega(op, "otro", Some(&lee));
        // Que el código sea público no enseña sus corridas.
        niega(op, "abierto", None);
        niega(op, "abierto", Some(&lee));
    }

    pasa("verify_now", "demo", &pide);
    niega("verify_now", "otro", Some(&pide));
    for token in [None, Some(lee.as_str()), Some(entra.as_str())] {
        niega("verify_now", "demo", token);
    }
    // Pedirla no deja administrarla, y ninguno de los tres entrega un resultado.
    for op in [
        "verify_cancel",
        "verify_dismiss",
        "verify_accept_rules",
        "verify_forget",
        "runner_claim",
        "runner_result",
    ] {
        for token in [&lee, &entra, &pide] {
            niega(op, "demo", Some(token));
        }
    }
    server.shutdown();
}
