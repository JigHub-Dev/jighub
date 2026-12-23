//! Lo que `jighubd` enlaza. La feature `person` de `jig-server` abre carpetas y ejecuta: tiene que estar apagada, y
//! ningún programa de la persona puede entrar en el árbol.
//!
//! `jig-server` todavía enlaza, sin usarlos, `jig-runner`, `jig-resolver`, `jig-scan`, `jig-agentkit` y `jig-dash`:
//! aquí solo se exige que `jighubd` no los pida por su cuenta. Cuando jig los haga opcionales, pasarán a prohibidos
//! en todo el árbol.

use std::process::Command;

use serde_json::Value;

/// `cargo metadata` de este paquete. Con un `[patch]` a una exportación local, `con-jig.sh` deja su ruta en
/// `JIGHUBD_PARCHE`, porque el `--config` de fuera no llega hasta aquí.
fn metadata() -> Value {
    let mut cargo = Command::new(env!("CARGO"));
    if let Some(parche) = std::env::var_os("JIGHUBD_PARCHE") {
        cargo.arg("--config").arg(parche);
    }
    let salida = cargo
        .args(["metadata", "--format-version", "1", "--offline"])
        .arg("--manifest-path")
        .arg(concat!(env!("CARGO_MANIFEST_DIR"), "/Cargo.toml"))
        .output()
        .unwrap();
    assert!(
        salida.status.success(),
        "{}",
        String::from_utf8_lossy(&salida.stderr)
    );
    serde_json::from_slice(&salida.stdout).unwrap()
}

#[test]
fn sin_la_feature_person_ni_programas_de_persona() {
    let m = metadata();
    let paquetes = m["packages"].as_array().unwrap();
    let id_de = |nombre: &str| {
        let p = paquetes.iter().find(|p| p["name"] == nombre);
        p.map(|p| p["id"].clone())
    };
    let nodos = m["resolve"]["nodes"].as_array().unwrap();
    let nodo = |id: &Value| nodos.iter().find(|n| &n["id"] == id).unwrap();

    let servidor = nodo(&id_de("jig-server").expect("jig-server en el árbol"));
    let features = servidor["features"].as_array().unwrap();
    assert!(
        !features.iter().any(|f| f == "person"),
        "jig-server con la feature person: {features:?}"
    );
    for programa in ["jig", "jigd"] {
        assert!(id_de(programa).is_none(), "el árbol trae {programa}");
    }
    let propio = paquetes.iter().find(|p| p["name"] == "jighubd").unwrap();
    for d in propio["dependencies"].as_array().unwrap() {
        let nombre = d["name"].as_str().unwrap();
        assert!(
            ![
                "jig-runner",
                "jig-resolver",
                "jig-scan",
                "jig-agentkit",
                "jig-dash",
                "jig-affected",
            ]
            .contains(&nombre),
            "jighubd pide {nombre}"
        );
    }
}
