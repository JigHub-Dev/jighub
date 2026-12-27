//! La red de muchas personas: el protocolo de jig por HTTPS (HTTP/2 y HTTP/1.1), los permisos de cada token, las
//! cuotas, los avisos y el diario de acceso. Los oyentes, la validación de tokens y las rutas de los runners son de
//! `jig-net`; aquí va lo que se monta a su lado.
//!
//! Salvo este archivo y `reply.rs`, es una copia de `crates/jig-server/src/net` de jig 311: cada archivo dice qué
//! cambia. No vinieron las pruebas de integración de jig (usan piezas privadas del motor).

// lang:file

mod all_events;
mod anonymous;
mod audit;
pub(crate) use jig_net::auth;
pub(crate) use jig_net::dpop;
mod config;
mod http;
use jig_net::{jwks, jwt};
use jig_types::tr;
mod limit;
mod policy;
mod reply;
mod scope;
mod tip;

use std::net::SocketAddr;
use std::path::Path;
use std::sync::Arc;

use jig_types::JigError;
use tokio::sync::Semaphore;

pub(crate) use config::NetConfig;

use crate::server::Server;
use crate::util::Result;
use config::Topes as _;

/// Lee la configuración de red (`<home>/jigd.toml`, o `explicit`). `None`: la red está apagada.
pub(crate) fn load_net_config(home: &Path, explicit: Option<&Path>) -> Result<Option<NetConfig>> {
    config::load(home, explicit)
}

/// Abre los oyentes en sus propios hilos. Todo lo que pueda estar mal en la configuración (claves que no se leen, un
/// certificado que no corresponde, una dirección ocupada) es un error aquí, antes de atender a nadie.
pub(crate) fn start(
    server: &Arc<Server>,
    home: &Path,
    cfg: NetConfig,
    buscador: Option<Arc<dyn crate::Buscador>>,
) -> Result<(Option<SocketAddr>, Option<SocketAddr>)> {
    let mut auth = auth::Authenticator::new(&cfg.issuers);
    auth.remember_at_most(cfg.max_dpop_proofs);
    // Sin esto el motor acepta `token_revoke` y por red no se corta nada.
    auth.follow(server.token_cutoffs());
    let copies = cfg.limits.copies;
    server.set_copy_caps(copies.total, copies.per_identity, copies.wait);
    server.set_copy_reads_per_identity(cfg.limits.copy_reads_per_identity);
    server.set_send_pace(cfg.send_window, cfg.send_min);
    // Lo que `health` dice de la red. Como en el motor, el primer valor se queda.
    server.set_dpop_clock(auth.clock_notice());
    auth.check_keys(http::wall_clock_ms()).map_err(|e| {
        JigError::invalid(tr!(
                es: "configuración de red inválida: {e}",
                en: "invalid network configuration: {e}"))
    })?;
    let access = audit::Access::open(home)?;
    // Los topes de disco los aplica el motor, y `health` mira con ellos las excepciones.
    server.set_net_limits(cfg.limits.clone());
    let issuers = cfg.issuers.iter().map(|i| (i.name.clone(), i.iss.clone()));
    server.set_net_issuers(issuers.collect());
    let auth = Arc::new(auth);
    // Cada flujo abierto y cada petición esperan en un hilo bloqueante: con menos hilos que plazas, los flujos
    // dejarían las peticiones en cola detrás de ellos.
    let (requests, streams) = cfg.limits.totals();
    let listen = jig_net::serve::ListenConfig {
        listen: cfg.listen,
        listen_http: cfg.listen_http,
        tls: cfg.tls.clone(),
        trusted_proxies: cfg.trusted_proxies.clone(),
        public_url: cfg.public_url.clone(),
        max_connections: cfg.max_connections,
        max_header_bytes: cfg.max_header_bytes,
        max_concurrent_streams: cfg.max_concurrent_streams,
        idle_timeout: cfg.idle_timeout,
        request_timeout: cfg.request_timeout,
        runner_requests: cfg.limits.requests,
        per_runner_requests: cfg.limits.per_identity_requests,
        blocking_threads: (requests.saturating_add(streams))
            .saturating_add(cfg.limits.requests)
            .saturating_add((cfg.max_in_flight / 4).max(1))
            .saturating_add(64),
    };
    let shared = Arc::new(http::Shared {
        server: Arc::clone(server),
        anon_in_flight: Arc::new(Semaphore::new((cfg.max_in_flight / 4).max(1))),
        requests: limit::Gate::new(
            cfg.limits.requests,
            cfg.limits.per_identity_requests,
            cfg.limits.per_ip_requests,
        ),
        // Menos plazas para las lecturas que para todo, para que quede alguna para escribir.
        reads: limit::Gate::new(
            (cfg.limits.requests - cfg.limits.requests / 4).max(1),
            cfg.limits.per_identity_requests,
            usize::MAX,
        ),
        streams: limit::Gate::new(
            cfg.limits.streams,
            cfg.limits.per_identity_streams,
            cfg.limits.per_ip_streams,
        ),
        own_requests: Default::default(),
        own_streams: Default::default(),
        org_requests: Default::default(),
        org_streams: Default::default(),
        connections: Default::default(),
        ips: Default::default(),
        opens: Default::default(),
        follows: Default::default(),
        clock: http::wall_clock_ms,
        limiter: Default::default(),
        presence: Default::default(),
        buscador,
        access,
        auth: Arc::clone(&auth),
        cfg,
    });
    let routes = Arc::new(http::Routes(shared));
    let handle = jig_net::serve::serve(listen, auth, Arc::clone(server), routes)?;
    Ok(handle.addrs())
}
