//! Lo retenido dice por la red de dónde viene, y lo dice el motor: jighub decide con ello quién puede aprobarlo.

mod comun;

use comun::{Casa, local, post};
use serde_json::{Value, json};

#[test]
fn un_injerto_retenido_dice_de_donde_viene_diga_lo_que_diga_su_motivo() {
    let casa = Casa::nueva("");
    let server = casa.abrir();
    let zona = "[[approval.zones]]\nname = \"z\"\npaths = [\"z*.txt\"]\n";
    local(
        &server,
        "project_create",
        json!({"project": "demo", "files": [
            {"path": "a.txt", "content": "uno\n"}, {"path": "jig.toml", "content": zona}]}),
    );
    local(
        &server,
        "trunk_create",
        json!({"project": "demo", "name": "v1", "from": "principal@1", "by": "ana",
               "purpose": "la versión 1"}),
    );
    let entra = |ruta: &str, motivo: &str| {
        let r = local(
            &server,
            "land",
            json!({"project": "demo", "agent": "a", "motive": motivo,
                   "files": [{"path": ruta, "content": "z\n"}]}),
        );
        r["result"].clone()
    };
    let de = entra("z1.txt", "uno")["approval"].clone();
    let origen = local(
        &server,
        "approve",
        json!({"project": "demo", "id": de, "by": "jefa", "human": "jefa"}),
    )["result"]["tx"]
        .clone();
    let miente = entra("z2.txt", "dos (injerto de v1@1)")["approval"].clone();
    let injerto = local(
        &server,
        "graft",
        json!({"project": "demo", "trunk": "v1", "source": format!("principal@{origen}"),
               "motive": "lleva", "agent": "b"}),
    )["result"]["approval"]
        .clone();

    let red = casa.servir(&server);
    let lee = casa.token("lee", "project:demo:read");
    let ver = |tronco: &str, id: &Value| {
        let args = json!({"project": "demo", "trunk": tronco, "id": id});
        let r = post(red, "approval", args, Some(&lee));
        assert_eq!(r.estado, 200, "{}", r.cuerpo);
        serde_json::from_str::<Value>(&r.cuerpo).unwrap()["result"].clone()
    };
    let llevado = ver("v1", &injerto);
    assert_eq!(llevado["provenance_v"], 1, "{llevado}");
    let viene = &llevado["grafted_from"];
    assert_eq!(
        (&viene["trunk"], &viene["from"], &viene["to"]),
        (&json!("principal"), &origen, &origen)
    );
    let suelto = ver("principal", &miente);
    assert_eq!(suelto["provenance_v"], 1, "{suelto}");
    assert_eq!(suelto.get("grafted_from"), Some(&Value::Null), "{suelto}");
    server.shutdown();
}
