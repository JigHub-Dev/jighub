//! `jighubd` acepta entero el `jigd.toml` que escribe `jighub-servidor.sh` (todas sus claves, con las lecturas sin
//! cuenta encendidas), lo que jig 309 deja añadir a la red (`send_window_s`, `send_min_kb`, `dpop_proofs`) y lo de la 316
//! (`history_objects_max` y `[auto_photos]`, que aquí no hace nada).

mod comun;

use comun::{Casa, post};
use jighubd::{Ajustes, abrir, servir_red};
use serde_json::json;

const DEL_SERVIDOR: &str = r#"
[net]
listen_http = "127.0.0.1:0"
behind_proxy = true
public_url = "https://jighub.test"
request_timeout_s = 120
public_reads = true
public_reads_include_private = true
trusted_proxies = ["127.0.0.1/32", "::1/128"]
max_connections = 2560
max_in_flight = 256
max_sse_streams = 1152
max_dpop_proofs = 400000

[net.limits]
per_identity_requests = 32
per_identity_streams = 16
reserve_requests = 32
reserve_streams = 16
per_ip_public = 8
per_ip_outsider_reads = 8
per_ip_outsider_units = 1200
per_ip_requests = 80
per_ip_streams = 64
projects_total_quota_gb = 2000
send_window_s = 60
send_min_kb = 16

[[net.limits.identity]]
issuer = "https://jighub.test"
client_id = "jighub-server"
sub = "jighub"
requests = 96
streams = 1024
projects_per_identity = 500
projects_quota_gb = 2000
dpop_proofs = 100000

[public]
rate_per_min = 600
burst = 600
subnet_factor = 4
max_response_bytes = 4194304

[auth]
approvers = "human"

[auth.issuers.principal]
iss = "https://jighub.test"
audience = "https://jighub.test"
jwks = "file://JWKS"
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
group_claim = "group"

[server]
host_only = true
trust_own_org_runners = true
projects_widen_filter = false
delete_backups_keep_days = 7
delete_backups_max = 20
delete_backups_max_mb = 5120

[intake]
land_max_mb = 128
import_max_mb = 2048
new_project_quota_mb = 2048
apply_max = 1
history_upload_ttl_s = 3600
history_objects_max = 1000000
disk_full_file = "MARCA"
history_pending_per_identity_mb = 2048
staging_slack_mb = 512
entries_per_commit = 15000

[quota]
files_per_project = 15000

[memory]
manifest_cache_mb = 16
index_cache_mb = 64

[auto_photos]
quiet_ms = 5000
max_gap_ms = 60000
min_gap_ms = 10000
keep = 40
keep_h = 24
max_mb = 256
min_free_mb = 2048
max_watches = 1000
poll_ms = 60000
"#;

#[test]
fn el_jigd_toml_del_servidor_entra_entero() {
    // La casa de prueba solo presta las claves públicas del emisor.
    let casa = Casa::nueva("");
    let etc = tempfile::tempdir().unwrap();
    let home = tempfile::tempdir().unwrap();
    let work = tempfile::tempdir().unwrap();
    let archivo = etc.path().join("jigd.toml");
    let jwks = casa.home.path().join("jwks.json");
    let marca = etc.path().join("disco-lleno");
    let texto = DEL_SERVIDOR
        .replace("JWKS", &jwks.display().to_string())
        .replace("MARCA", &marca.display().to_string());
    std::fs::write(&archivo, texto).unwrap();

    let mut ajustes = Ajustes::new(home.path().to_path_buf(), work.path().to_path_buf());
    ajustes.net_config = Some(archivo.clone());
    let server = abrir(&ajustes).unwrap();
    let (_, red) = servir_red(&server, home.path(), Some(&archivo), None)
        .unwrap()
        .unwrap();
    let r = post(red.unwrap(), "log", json!({"project": "demo"}), None);
    assert_eq!(r.estado, 401, "{r:?}");
    server.shutdown();
}
