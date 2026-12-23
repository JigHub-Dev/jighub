//! `token_revoke` tiene que cortar por la red: el motor anota la revocación, pero quien valida los tokens es la capa
//! de red de aquí y solo la mira si sigue las del motor (`Authenticator::follow`).

mod comun;

use comun::{Casa, ahora, crear, local, post};
use serde_json::json;

#[test]
fn token_revoke_corta_los_tokens_por_la_red() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    crear(&server, "demo");
    let red = casa.servir(&server);

    let t = ahora();
    let demo = json!({"project": "demo"});
    let viejo = casa.token_de("bot", "all:read", t - 20);
    let nuevo = casa.token_de("bot", "all:read", t - 5);
    let ajeno = casa.token_de("otro", "all:read", t - 20);
    let leer = |token: &str| post(red, "log", demo.clone(), Some(token));
    assert_eq!(leer(&viejo).estado, 200, "{:?}", leer(&viejo));

    let revocar = json!({"sub": "bot", "before": t - 10});
    // Sin `all:tokens` no se revoca nada, por mucho que se tenga sobre un proyecto u otras clases de todo.
    for alcance in [
        "project:demo:*",
        "project:demo:admin",
        "project:demo:tokens",
        "all:read all:land all:runners all:create all:trunk",
    ] {
        let sin = casa.token("sin", alcance);
        let r = post(red, "token_revoke", revocar.clone(), Some(&sin));
        assert_eq!(r.estado, 403, "{alcance}: {r:?}");
        assert_eq!(leer(&viejo).estado, 200, "{alcance} cortó algo");
    }

    // La pide por la red quien administra tokens.
    let admin = casa.token("admin", "all:tokens");
    let r = post(red, "token_revoke", revocar, Some(&admin));
    assert_eq!(r.estado, 200, "{r:?}");

    let r = leer(&viejo);
    assert_eq!(r.estado, 401, "el token revocado sigue entrando: {r:?}");
    assert_eq!(leer(&nuevo).estado, 200);
    assert_eq!(leer(&ajeno).estado, 200);

    // `admin` de todo concede todas las clases, también esta (jig: «solo all:tokens o all:admin»).
    let jefa = casa.token("jefa", "all:admin");
    let r = post(
        red,
        "token_revoke",
        json!({"sub": "nadie", "before": t}),
        Some(&jefa),
    );
    assert_eq!(r.estado, 200, "{r:?}");

    // Y la que entra por el socket local corta igual.
    local(&server, "token_revoke", json!({"sub": "otro", "before": t}));
    let r = leer(&ajeno);
    assert_eq!(r.estado, 401, "{r:?}");
    server.shutdown();
}
