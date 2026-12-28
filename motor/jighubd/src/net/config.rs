// Copiado de jig 311, crates/jig-server/src/net/config.rs (Apache-2.0).
// Cambios: sin `host_only`, `agent_reads`, `[resolver]`, `[auto_photos]`, `unconfined` ni los cargadores que jig publica
// (`load_memory`, `load_delegates`…); los tipos de los topes son los del motor. El archivo se acepta entero, como en `jigd`, aunque aquí
// esas claves no hagan nada. `public_reads` va apagado por omisión.

//! The network section of the server's configuration: `<home>/jigd.toml` (or `--net-config <file>`).
//!
//! The network is off unless the file has a `[net]` table. Example:
//!
//! ```toml
//! [net]
//! listen = "127.0.0.1:7443"
//! tls_cert = "/etc/jig/cert.pem"
//! tls_key = "/etc/jig/key.pem"
//! public_url = "https://jigd.example.com"
//!
//! [delegates]
//! allow = ["alice"]   # system users that may `jig land --author` on the local socket
//!
//! [auth]
//! approvers = "human"
//!
//! [auth.issuers.main]
//! iss = "https://issuer.example.com"
//! audience = "https://jigd.example.com"
//! jwks = "https://issuer.example.com/jwks.json"   # or "file:///etc/jig/issuer-jwks.json"
//! algs = ["Ed25519"]
//! dpop = "required"
//! ```

// Se acepta el archivo entero, también lo que aquí no hace nada: sobran campos a propósito.
#![allow(dead_code)]
// lang:file

use jig_types::{msg, tr};

use std::collections::BTreeMap;
use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::time::Duration;

use jig_types::JigError;
use serde::Deserialize;

use crate::copy_slots::CopyCaps;

use super::jwks::{self, JwksUrl};
use super::jwt::Alg;
use crate::util::Result;
use jig_net::auth::normalize_typ;
pub(crate) use jig_net::auth::{DpopMode, IssuerConfig, KeySource};
pub(crate) use jig_net::serve::Cidr;

pub use crate::util::NET_CONFIG_FILE;

fn bad(message: impl std::fmt::Display) -> JigError {
    JigError::invalid(tr!(
        es: "configuración de red inválida: {message}",
        en: "invalid network configuration: {message}"))
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct FileConfig {
    /// What a command run inside a folder may read besides its own project: `"all"` (the default),
    /// `"own"`, or a list of project names.
    agent_reads: Option<AgentReads>,
    net: Option<NetSection>,
    #[serde(default)]
    server: ServerSection,
    #[serde(default)]
    auth: AuthSection,
    #[serde(default)]
    delegates: DelegatesSection,
    #[serde(default)]
    public: PublicSection,
    /// Read by `load_auto_gc`.
    #[serde(default)]
    #[allow(dead_code)]
    gc: crate::autogc::AutoGc,
    /// Read by `load_intake`.
    #[serde(default)]
    #[allow(dead_code)]
    intake: crate::usage::Intake,
    /// Read by `load_intake`.
    #[serde(default)]
    #[allow(dead_code)]
    quota: Option<toml::Value>,
    #[serde(default)]
    resolver: ResolverSection,
    #[serde(default)]
    projects: BTreeMap<String, ProjectSection>,
    #[serde(default)]
    memory: MemorySection,
    #[serde(default)]
    auto_photos: AutoPhotosSection,
}

/// `[auto_photos]`: when `jigd` photographs an open folder by itself. There are none here.
#[derive(Debug, Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct AutoPhotosSection {
    quiet_ms: Option<u64>,
    max_gap_ms: Option<u64>,
    min_gap_ms: Option<u64>,
    keep: Option<usize>,
    keep_h: Option<u64>,
    max_mb: Option<u64>,
    min_free_mb: Option<u64>,
    max_watches: Option<usize>,
    poll_ms: Option<u64>,
}

/// `[memory]`: the ceilings of what the server keeps parsed, for all projects together.
#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct MemorySection {
    manifest_cache_mb: Option<u64>,
    index_cache_mb: Option<u64>,
}

/// `[projects.<name>]`: what only the administrator may open for one project.
#[derive(Debug, Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct ProjectSection {
    sandbox: ProjectSandbox,
}

/// `[projects.<name>.sandbox]`.
#[derive(Debug, Default, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct ProjectSandbox {
    /// `jig.toml` may turn the isolation of the resolver and the repairer off (`sandbox = false`).
    unconfined: bool,
}

/// `[resolver]` of `jigd.toml`: what the owner of the machine accepts for the agents of every project.
#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct ResolverSection {
    /// Linux: run resolvers and repairers under Landlock alone when `bwrap` does not work (default
    /// false: they do not run).
    #[serde(default)]
    allow_landlock_only: bool,
}

/// `[server]`: how this server behaves, whatever any project says.
#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct ServerSection {
    /// Run no command of any project (P16 §3). Absent: on when `[net]` listens outside loopback.
    host_only: Option<bool>,
    /// Whether runners of one organisation confirm each other's failures (default false).
    #[serde(default)]
    trust_own_org_runners: bool,
    /// Whether a project's `[land]` may accept more than the server's filter (default true;
    /// `host_only` never lets it).
    projects_widen_filter: Option<bool>,
    /// What is kept of `backups-before-delete` (see `DeleteBackups`).
    delete_backups_keep_days: Option<u64>,
    delete_backups_max: Option<u64>,
    delete_backups_max_mb: Option<u64>,
    /// How long a server told to stop lets what it is serving finish (default 30).
    shutdown_grace_s: Option<u64>,
}

/// Who may declare the author of a change on someone else's behalf (P3 §3.1) on the local socket;
/// over the network the `act_as` claim of the token says it.
#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct DelegatesSection {
    #[serde(default)]
    allow: Vec<String>,
}

/// `[public]`: the limits of reading without a token (P11). A project is public only when an
/// administrator declares it (`project_access`); these numbers bound what an anonymous reader costs.
#[derive(Debug, Deserialize)]
#[serde(default, deny_unknown_fields)]
struct PublicSection {
    /// Cost units a single address may spend per minute (a small read costs 1, `diff` with `all` 60).
    rate_per_min: u32,
    /// The most units an address may have saved up.
    burst: u32,
    /// The address block (IPv4 /24, IPv6 /48) may spend this many times the budget of one address.
    subnet_factor: u32,
    /// Longest answer an anonymous request may get; a bigger one is refused with 413.
    max_response_bytes: usize,
}

impl Default for PublicSection {
    fn default() -> Self {
        PublicSection {
            rate_per_min: 1000,
            burst: 1000,
            subnet_factor: 4,
            max_response_bytes: 4 * 1024 * 1024,
        }
    }
}

/// The validated limits of anonymous reading.
#[derive(Debug, Clone, Copy)]
pub struct PublicLimits {
    pub rate_per_min: u32,
    pub burst: u32,
    pub subnet_factor: u32,
    pub max_response_bytes: usize,
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct NetSection {
    /// Read by `load_intake`.
    #[serde(default)]
    #[allow(dead_code)]
    import_allow_private: bool,
    /// `host:port` of the HTTPS listener (HTTP/2 and HTTP/1.1 over rustls).
    listen: Option<String>,
    tls_cert: Option<PathBuf>,
    tls_key: Option<PathBuf>,
    /// The URL clients use; `htu` of DPoP proofs is checked against it, not against `Host`.
    public_url: Option<String>,
    /// Whether projects declared public are read by those outside them: without a token (P11) or
    /// with one that has no permission on the project. `false` answers them as for a private one.
    // En jighubd, apagado si no se enciende a propósito (en jig, encendido). Sin la clave, se avisa al arrancar.
    public_reads: Option<bool>,
    /// `true` publishes the `[export] private` paths of public projects: whoever reads one without
    /// a permission on it gets the whole project, history included. `[export] private` still keeps
    /// them out of `jig export` and the Git mirror.
    #[serde(default)]
    public_reads_include_private: bool,
    /// Which `[auth.issuers.<name>]` `jig runner login` uses; needed only with several.
    login_issuer: Option<String>,
    /// A plain HTTP listener for a TLS-terminating proxy: loopback only unless `behind_proxy`.
    listen_http: Option<String>,
    #[serde(default)]
    behind_proxy: bool,
    /// The addresses (CIDR) of the proxies whose `X-Forwarded-For` is believed.
    #[serde(default)]
    trusted_proxies: Vec<String>,
    /// `[net.limits]`: the caps per identity and per address.
    #[serde(default)]
    limits: LimitsSection,
    #[serde(default = "d_max_connections")]
    max_connections: usize,
    #[serde(default = "d_max_in_flight")]
    max_in_flight: usize,
    #[serde(default = "d_max_streams")]
    max_sse_streams: usize,
    #[serde(default = "d_max_dpop_proofs")]
    max_dpop_proofs: usize,
    #[serde(default = "d_concurrent_streams")]
    max_concurrent_streams: u32,
    #[serde(default = "d_header_bytes")]
    max_header_bytes: u32,
    #[serde(default = "d_idle")]
    idle_timeout_s: u64,
    #[serde(default = "d_request_timeout")]
    request_timeout_s: u64,
    #[serde(default = "d_keepalive")]
    sse_keepalive_s: u64,
}

#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct LimitsSection {
    /// What one identity holds at once; by default a quarter of `max_in_flight` / `max_sse_streams`.
    per_identity_requests: Option<usize>,
    per_identity_streams: Option<usize>,
    /// Places that the identities of `[[net.limits.identity]]` cannot take; by default a quarter.
    reserve_requests: Option<usize>,
    reserve_streams: Option<usize>,
    /// Requests without a token at once from one address (IPv6: one /64).
    per_ip_public: Option<usize>,
    /// Requests and streams with a token at once from one address, outside the exceptions; by default
    /// half of the shared places.
    per_ip_requests: Option<usize>,
    per_ip_streams: Option<usize>,
    /// `project_copy` at once, in total and per person, and how long one waits for a place.
    copies: Option<usize>,
    copies_per_identity: Option<usize>,
    copy_reads_per_identity: Option<usize>,
    copy_wait_s: Option<u64>,
    /// Open connections from one address (IPv6: one /64); trusted proxies are not counted.
    per_ip_connections: Option<usize>,
    /// An answer being sent has no time limit while it moves: its connection is closed when
    /// `send_window_s` passes with fewer than `send_min_kb` KiB taken.
    send_window_s: Option<u64>,
    send_min_kb: Option<u64>,
    /// Requests and streams at once of all the people of one organization (the `responsible` of a
    /// token whose `responsible_kind` is `org`); by default half of the shared places.
    per_org_requests: Option<usize>,
    per_org_streams: Option<usize>,
    /// Units a minute one person may spend in heavy reads.
    read_units_per_min: Option<u32>,
    /// Projects one identity may own, made over the network without `all:admin`.
    projects_per_identity: Option<u64>,
    /// What the quotas of those projects may add up to, in GiB.
    projects_quota_gb: Option<u64>,
    /// The same two, for all the identities of one verified organization.
    projects_per_org: Option<u64>,
    projects_per_org_quota_gb: Option<u64>,
    /// The same two for the whole server, whoever owns the projects.
    projects_total: Option<u64>,
    projects_total_quota_gb: Option<u64>,
    /// Jobs of `[tasks]` waiting for a runner: of one identity in one project, of one project, and
    /// of the whole server.
    jobs_waiting_per_identity: Option<usize>,
    jobs_waiting_per_project: Option<usize>,
    jobs_waiting_total: Option<usize>,
    /// Bytes of `env`, outbox address and token the waiting jobs of the whole server may hold.
    jobs_waiting_bytes_total: Option<usize>,
    /// Reads at once from one address of public projects by tokens without a scope on them (and the
    /// anonymous ones of that address, counted together).
    per_ip_outsider_reads: Option<usize>,
    /// Units a minute that all those tokens spend from one address, whoever they belong to.
    per_ip_outsider_units: Option<u32>,
    #[serde(default)]
    identity: Vec<IdentitySection>,
}

/// One identity with its own places, told apart by what its validated token says.
#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct IdentitySection {
    issuer: String,
    client_id: String,
    sub: String,
    requests: Option<usize>,
    streams: Option<usize>,
    /// `project_copy` at once when the token names no person; by default, and at most, one less than
    /// the total (at least 1).
    copies: Option<usize>,
    read_units_per_min: Option<u32>,
    per_org_requests: Option<usize>,
    per_org_streams: Option<usize>,
    projects_per_identity: Option<u64>,
    projects_quota_gb: Option<u64>,
    /// DPoP proofs its token's person may have alive at once, in place of the common cap.
    dpop_proofs: Option<usize>,
}

pub(crate) use jig_server::{NetExempt as Exempt, NetLimits as Limits};

/// Lo que la red pregunta a los topes. En jig son métodos suyos y privados: los tipos son los de jig, que el motor
/// necesita para `[net.limits]` (`Server::set_net_limits`).
pub(crate) trait Topes {
    /// Whether a token's client is that of some exception, whatever its subject: a service such as a
    /// web app also carries the tokens of the people who use it.
    fn lists_client(&self, issuer: &str, client_id: Option<&str>) -> bool;
    /// The exception a validated token falls under: issuer, `client_id` and `sub`, all three.
    fn exempt_of(&self, issuer: &str, client_id: Option<&str>, sub: &str) -> Option<&Exempt>;
    /// Every place there is, shared and reserved: `(requests, streams)`.
    fn totals(&self) -> (usize, usize);
}

impl Topes for Limits {
    fn lists_client(&self, issuer: &str, client_id: Option<&str>) -> bool {
        self.exempt.iter().any(|e| {
            client_id == Some(e.client_id.as_str()) && e.issuers.iter().any(|i| i == issuer)
        })
    }

    fn exempt_of(&self, issuer: &str, client_id: Option<&str>, sub: &str) -> Option<&Exempt> {
        self.exempt.iter().find(|e| {
            e.sub == sub
                && client_id == Some(e.client_id.as_str())
                && e.issuers.iter().any(|i| i == issuer)
        })
    }

    fn totals(&self) -> (usize, usize) {
        self.exempt
            .iter()
            .fold((self.requests, self.streams), |(r, s), e| {
                (r.saturating_add(e.requests), s.saturating_add(e.streams))
            })
    }
}

fn d_max_connections() -> usize {
    256
}
fn d_max_in_flight() -> usize {
    128
}
fn d_max_dpop_proofs() -> usize {
    super::dpop::MAX_REMEMBERED
}
fn d_max_streams() -> usize {
    64
}
fn d_concurrent_streams() -> u32 {
    100
}
fn d_header_bytes() -> u32 {
    32 * 1024
}
fn d_idle() -> u64 {
    60
}
fn d_request_timeout() -> u64 {
    30
}
fn d_keepalive() -> u64 {
    15
}

#[derive(Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
struct AuthSection {
    /// `human` (default): only an identity with an authenticated `human` claim decides approvals;
    /// `any`: an agent with `all:approve` may, never on its own change.
    approvers: Option<String>,
    #[serde(default)]
    issuers: BTreeMap<String, IssuerSection>,
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct IssuerSection {
    iss: String,
    audience: String,
    /// The key set (JWKS): `https://…` (downloaded, cached, renewed) or `file://<path>` (read from disk).
    jwks: String,
    /// PEM bundle of the certificates that vouch for the `jwks` server (default: the system's).
    jwks_ca_file: Option<PathBuf>,
    #[serde(default = "d_jwks_timeout")]
    jwks_timeout_s: u64,
    #[serde(default = "d_jwks_max")]
    jwks_max_bytes: usize,
    #[serde(default = "d_algs")]
    algs: Vec<String>,
    /// `required` (default), `optional` or `off`.
    dpop: Option<String>,
    #[serde(default = "d_dpop_algs")]
    dpop_algs: Vec<String>,
    #[serde(default = "d_dpop_window")]
    dpop_window_s: u64,
    #[serde(default = "d_typ")]
    typ: Vec<String>,
    #[serde(default = "d_lifetime")]
    max_lifetime_s: u64,
    #[serde(default = "d_leeway")]
    leeway_s: u64,
    #[serde(default = "d_scope_claim")]
    scope_claim: String,
    #[serde(default = "d_true")]
    require_client_id: bool,
    #[serde(default = "d_cache")]
    jwks_cache_s: u64,
    #[serde(default = "d_refresh")]
    jwks_min_refresh_s: u64,
    revoked_file: Option<PathBuf>,
    #[serde(default = "d_token_bytes")]
    max_token_bytes: usize,
    /// The claim whose value is the group of an identity; without it this issuer gives none.
    group_claim: Option<String>,
}

fn d_algs() -> Vec<String> {
    vec!["Ed25519".into()]
}
fn d_dpop_algs() -> Vec<String> {
    vec!["Ed25519".into(), "ES256".into()]
}
fn d_dpop_window() -> u64 {
    60
}
fn d_typ() -> Vec<String> {
    vec!["at+jwt".into()]
}
fn d_lifetime() -> u64 {
    300
}
fn d_leeway() -> u64 {
    5
}
fn d_scope_claim() -> String {
    "scope".into()
}
fn d_true() -> bool {
    true
}
fn d_cache() -> u64 {
    300
}
fn d_refresh() -> u64 {
    10
}
fn d_jwks_timeout() -> u64 {
    5
}
fn d_jwks_max() -> usize {
    256 * 1024
}
fn d_token_bytes() -> usize {
    8192
}

/// Who may decide approvals over the network.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Approvers {
    /// Only an identity whose token names a `human` (rule F5, the default).
    Human,
    /// Any identity with `all:approve`, never the author of the change.
    Any,
}

/// The validated network configuration.
#[derive(Debug, Clone)]
pub struct NetConfig {
    pub listen: Option<SocketAddr>,
    pub tls: Option<(PathBuf, PathBuf)>,
    pub listen_http: Option<SocketAddr>,
    pub public_url: String,
    pub public_reads: bool,
    pub public_reads_include_private: bool,
    pub max_connections: usize,
    pub max_in_flight: usize,
    pub max_sse_streams: usize,
    pub max_dpop_proofs: usize,
    pub max_concurrent_streams: u32,
    pub max_header_bytes: u32,
    pub idle_timeout: Duration,
    pub request_timeout: Duration,
    pub sse_keepalive: Duration,
    pub approvers: Approvers,
    /// Connections from these write the client's address in `X-Forwarded-For`; empty without
    /// `behind_proxy`.
    pub(crate) trusted_proxies: Vec<Cidr>,
    pub(crate) limits: Limits,
    /// What a big answer has to move in each window for its connection to be kept.
    pub(crate) send_window: Duration,
    pub(crate) send_min: u64,
    /// `dpop_proofs` of each `[[net.limits.identity]]`, in the order of the exceptions.
    pub(crate) dpop_proofs: Vec<Option<usize>>,
    pub public: PublicLimits,
    pub(crate) issuers: Vec<IssuerConfig>,
    /// The `iss` that `GET /v1/auth-info` tells a client to log in with.
    pub(crate) login_issuer: Option<String>,
}

fn resolve(base: &Path, path: PathBuf) -> PathBuf {
    if path.is_absolute() {
        path
    } else {
        base.join(path)
    }
}

fn parse_addr(what: &str, text: &str) -> Result<SocketAddr> {
    text.parse().map_err(|_| {
        bad(tr!(
                es: "{what} = \"{text}\" no es una dirección host:puerto",
                en: "{what} = \"{text}\" is not a host:port address"
        ))
    })
}

fn parse_algs(what: &str, names: &[String]) -> Result<Vec<Alg>> {
    if names.is_empty() {
        return Err(bad(tr!(
            es: "{what}: la lista de algoritmos está vacía",
            en: "{what}: the list of algorithms is empty")));
    }
    names
        .iter()
        .map(|name| {
            Alg::from_name(name).ok_or_else(|| {
                bad(tr!(
                        es: "{what}: el algoritmo \"{name}\" no tiene verificador compilado (hay: Ed25519, EdDSA, ES256, RS256); `none` nunca se acepta",
                        en: "{what}: algorithm \"{name}\" has no compiled verifier (available: Ed25519, EdDSA, ES256, RS256); `none` is never accepted"
                ))
            })
        })
        .collect()
}

/// Reads `<home>/jigd.toml` (or `explicit`). `Ok(None)` when there is no file or it has no `[net]`
/// table: the network stays off and nothing changes for current clients.
pub fn load(home: &Path, explicit: Option<&Path>) -> Result<Option<NetConfig>> {
    let path = explicit.map_or_else(|| home.join(NET_CONFIG_FILE), Path::to_path_buf);
    let text = match std::fs::read_to_string(&path) {
        Ok(text) => text,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound && explicit.is_none() => {
            return Ok(None);
        }
        Err(e) => {
            return Err(bad(
                tr!(es: "no se pudo leer {}: {e}", en: "could not read {}: {e}", path.display()),
            ));
        }
    };
    let base = path.parent().unwrap_or(Path::new("."));
    parse(&text, base)
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(untagged)]
pub(crate) enum AgentReads {
    /// `"all"` or `"own"`.
    Word(String),
    Projects(Vec<String>),
}

pub(crate) fn parse(text: &str, base: &Path) -> Result<Option<NetConfig>> {
    let file: FileConfig = toml::from_str(text).map_err(|e| bad(e.message()))?;
    let Some(net) = file.net else {
        return Ok(None);
    };
    let listen = net
        .listen
        .as_deref()
        .map(|t| parse_addr("listen", t))
        .transpose()?;
    let listen_http = net
        .listen_http
        .as_deref()
        .map(|t| parse_addr("listen_http", t))
        .transpose()?;
    if listen.is_none() && listen_http.is_none() {
        return Err(bad(msg!(
            es: "[net] necesita listen o listen_http",
            en: "[net] needs listen or listen_http"
        )
        .get()));
    }
    let tls =
        match (net.tls_cert, net.tls_key) {
            (Some(c), Some(k)) => Some((resolve(base, c), resolve(base, k))),
            (None, None) => None,
            _ => return Err(bad(
                msg!(es: "tls_cert y tls_key van juntos", en: "tls_cert and tls_key go together")
                    .get(),
            )),
        };
    if let Some(addr) = listen
        && tls.is_none()
        && !addr.ip().is_loopback()
    {
        return Err(bad(tr!(
                es: "listen = \"{addr}\" sin TLS: fuera de 127.0.0.1 hace falta tls_cert y tls_key (o usa listen_http detrás de un proxy con behind_proxy = true)",
                en: "listen = \"{addr}\" without TLS: outside 127.0.0.1 it needs tls_cert and tls_key (or use listen_http behind a proxy with behind_proxy = true)"
        )));
    }
    if let Some(addr) = listen_http
        && !addr.ip().is_loopback()
        && !net.behind_proxy
    {
        return Err(bad(tr!(
                es: "listen_http = \"{addr}\" sin TLS fuera de 127.0.0.1: solo se admite con behind_proxy = true, detrás de un proxy que termine TLS",
                en: "listen_http = \"{addr}\" without TLS outside 127.0.0.1: only allowed with behind_proxy = true, behind a proxy that terminates TLS"
        )));
    }
    if !net.trusted_proxies.is_empty() && !net.behind_proxy {
        return Err(bad(msg!(
            es: "trusted_proxies solo tiene sentido con behind_proxy = true",
            en: "trusted_proxies only makes sense with behind_proxy = true"
        )
        .get()));
    }
    if net.behind_proxy
        && net.trusted_proxies.is_empty()
        && listen_http.is_some_and(|a| !a.ip().is_loopback())
    {
        return Err(bad(
            msg!(
                es: "behind_proxy con listen_http fuera de 127.0.0.1 necesita trusted_proxies = [\"<ip del proxy>/32\"]",
                en: "behind_proxy with listen_http outside 127.0.0.1 needs trusted_proxies = [\"<proxy ip>/32\"]"
            ).get(),
        ));
    }
    let proxies = if net.behind_proxy && net.trusted_proxies.is_empty() {
        vec!["127.0.0.0/8".to_string(), "::1/128".to_string()]
    } else {
        net.trusted_proxies.clone()
    };
    let trusted_proxies = proxies
        .iter()
        .map(|t| {
            Cidr::parse(t).ok_or_else(|| {
                bad(tr!(
                        es: "trusted_proxies: \"{t}\" no es una dirección o un bloque CIDR (ni /0)",
                        en: "trusted_proxies: \"{t}\" is not an address or a CIDR block (nor /0)"
                ))
            })
        })
        .collect::<Result<Vec<_>>>()?;
    let public_url = match net.public_url {
        Some(url) => {
            if !url.starts_with("https://") && !url.starts_with("http://") {
                return Err(bad(msg!(
                    es: "public_url debe empezar por https:// (o http://)",
                    en: "public_url must start with https:// (or http://)"
                )
                .get()));
            }
            url.trim_end_matches('/').to_string()
        }
        None => {
            let (scheme, addr) = match (listen, tls.is_some()) {
                (Some(addr), true) => ("https", addr),
                (Some(addr), false) => ("http", addr),
                (None, _) => ("http", listen_http.expect("listen_http is set")),
            };
            format!("{scheme}://{addr}")
        }
    };
    let approvers = match file.auth.approvers.as_deref() {
        None | Some("human") => Approvers::Human,
        Some("any") => Approvers::Any,
        Some(other) => {
            return Err(bad(tr!(
                    es: "[auth] approvers = \"{other}\": debe ser \"human\" o \"any\"",
                    en: "[auth] approvers = \"{other}\": must be \"human\" or \"any\""
            )));
        }
    };
    if file.auth.issuers.is_empty() {
        return Err(bad(msg!(
            es: "la red está activada pero no hay ningún emisor: añade [auth.issuers.<nombre>]",
            en: "the network is on but there is no issuer: add [auth.issuers.<name>]"
        )
        .get()));
    }
    let mut issuers = Vec::new();
    let auth_issuers = file.auth.issuers;
    for (name, i) in auth_issuers {
        let what = format!("[auth.issuers.{name}]");
        let source = if let Some(path) = i.jwks.strip_prefix("file://") {
            if path.is_empty() {
                return Err(bad(tr!(
                    es: "{what}: jwks = \"file://\" no trae una ruta",
                    en: "{what}: jwks = \"file://\" has no path")));
            }
            KeySource::JwksFile(resolve(base, PathBuf::from(path)))
        } else if i.jwks.starts_with("https://") {
            jwks::check_url(&i.jwks).map_err(|e| bad(format!("{what}: jwks: {e}")))?;
            if i.jwks_timeout_s == 0 || i.jwks_max_bytes == 0 {
                return Err(bad(tr!(
                        es: "{what}: jwks_timeout_s y jwks_max_bytes deben ser mayores que 0",
                        en: "{what}: jwks_timeout_s and jwks_max_bytes must be greater than 0"
                )));
            }
            KeySource::JwksUrl(JwksUrl {
                url: i.jwks.clone(),
                ca_file: i.jwks_ca_file.clone().map(|p| resolve(base, p)),
                timeout: Duration::from_secs(i.jwks_timeout_s),
                max_bytes: i.jwks_max_bytes,
            })
        } else {
            return Err(bad(tr!(
                    es: "{what}: jwks debe ser una URL https:// o file://<ruta>",
                    en: "{what}: jwks must be an https:// URL or file://<path>"
            )));
        };
        if i.jwks_ca_file.is_some() && !matches!(source, KeySource::JwksUrl(_)) {
            return Err(bad(tr!(
                    es: "{what}: jwks_ca_file solo tiene sentido con jwks = \"https://…\"",
                    en: "{what}: jwks_ca_file only makes sense with jwks = \"https://…\""
            )));
        }
        if i.iss.is_empty() || i.audience.is_empty() {
            return Err(bad(tr!(
                    es: "{what}: iss y audience no pueden estar vacíos",
                    en: "{what}: iss and audience cannot be empty"
            )));
        }
        let dpop = match i.dpop.as_deref() {
            None | Some("required") => DpopMode::Required,
            Some("optional") => DpopMode::Optional,
            Some("off") => DpopMode::Off,
            Some(other) => {
                return Err(bad(tr!(
                        es: "{what}: dpop = \"{other}\" debe ser required, optional u off",
                        en: "{what}: dpop = \"{other}\" must be required, optional or off"
                )));
            }
        };
        if i.max_lifetime_s == 0 || i.dpop_window_s == 0 {
            return Err(bad(tr!(
                    es: "{what}: max_lifetime_s y dpop_window_s deben ser mayores que 0",
                    en: "{what}: max_lifetime_s and dpop_window_s must be greater than 0"
            )));
        }
        issuers.push(IssuerConfig {
            algs: parse_algs(&format!("{what} algs"), &i.algs)?,
            dpop_algs: parse_algs(&format!("{what} dpop_algs"), &i.dpop_algs)?,
            name,
            iss: i.iss,
            audience: i.audience,
            source,
            dpop,
            dpop_window_s: i.dpop_window_s,
            typ: i.typ.iter().map(|t| normalize_typ(t)).collect(),
            max_lifetime_s: i.max_lifetime_s,
            leeway_s: i.leeway_s,
            scope_claim: i.scope_claim,
            require_client_id: i.require_client_id,
            jwks_cache_s: i.jwks_cache_s,
            jwks_min_refresh_s: i.jwks_min_refresh_s,
            revoked_file: i.revoked_file.map(|p| resolve(base, p)),
            max_token_bytes: i.max_token_bytes,
            group_claim: i.group_claim,
        });
    }
    let login_issuer = match &net.login_issuer {
        Some(name) => Some(
            issuers
                .iter()
                .find(|i| &i.name == name)
                .ok_or_else(|| {
                    bad(tr!(
                    es: "login_issuer: no hay [auth.issuers.{name}]",
                    en: "login_issuer: there is no [auth.issuers.{name}]"))
                })?
                .iss
                .clone(),
        ),
        None if issuers.len() == 1 => Some(issuers[0].iss.clone()),
        None => None,
    };
    let max_connections = net.max_connections.max(1);
    let max_in_flight = net.max_in_flight.max(1);
    let max_sse_streams = net.max_sse_streams.max(1);
    let dpop_proofs = net.limits.identity.iter().map(|i| i.dpop_proofs).collect();
    let pace = |value: Option<u64>, key: &str, default: u64| match value {
        Some(0) => Err(bad(
            tr!(es: "[net.limits] {key} no puede ser 0", en: "[net.limits] {key} cannot be 0"),
        )),
        other => Ok(other.unwrap_or(default)),
    };
    let window = pace(
        net.limits.send_window_s,
        "send_window_s",
        crate::answer::WINDOW.as_secs(),
    )?;
    let min_kb = pace(
        net.limits.send_min_kb,
        "send_min_kb",
        crate::answer::MIN_BYTES >> 10,
    )?;
    let limits = limits_of(
        net.limits,
        &issuers,
        max_in_flight,
        max_sse_streams,
        max_connections,
    )?;
    Ok(Some(NetConfig {
        public_reads: net.public_reads.unwrap_or_else(|| {
            eprintln!(
                "jighubd: [net] no trae public_reads; los proyectos públicos no se leen sin alcance \
                 (public_reads = true lo enciende)"
            );
            false
        }),
        public_reads_include_private: net.public_reads_include_private,
        login_issuer,
        listen,
        tls,
        listen_http,
        public_url,
        max_connections,
        max_in_flight,
        max_sse_streams,
        max_dpop_proofs: net.max_dpop_proofs.max(1),
        max_concurrent_streams: net.max_concurrent_streams.max(1),
        max_header_bytes: net.max_header_bytes.max(1024),
        idle_timeout: Duration::from_secs(net.idle_timeout_s.max(1)),
        request_timeout: Duration::from_secs(net.request_timeout_s.max(1)),
        sse_keepalive: Duration::from_secs(net.sse_keepalive_s.max(1)),
        approvers,
        trusted_proxies,
        limits,
        send_window: Duration::from_secs(window),
        send_min: min_kb.saturating_mul(1024),
        dpop_proofs,
        public: PublicLimits {
            rate_per_min: file.public.rate_per_min.max(1),
            burst: file.public.burst.max(1),
            subnet_factor: file.public.subnet_factor.max(1),
            max_response_bytes: file.public.max_response_bytes.max(1024),
        },
        issuers,
    }))
}

/// The longest `copy_wait_s`: a request waiting holds its place and a thread.
const MAX_COPY_WAIT_S: u64 = 60;

impl NetConfig {
    /// The cap of DPoP proofs that the exception of `who` sets, if it falls under one that does.
    pub(crate) fn dpop_most(&self, who: &jig_net::auth::Principal) -> Option<usize> {
        let found = self
            .limits
            .exempt_of(&who.issuer, who.client_id.as_deref(), &who.sub)?;
        let mut all = self.limits.exempt.iter().zip(&self.dpop_proofs);
        all.find(|(e, _)| std::ptr::eq(*e, found))?
            .1
            .map(|n| n.max(1))
    }
}

/// The places of `[net.limits]`. With exceptions, each one has its own and the rest share what is
/// left of the total, never less than the reserve: neither side can leave the other out.
fn limits_of(
    section: LimitsSection,
    issuers: &[IssuerConfig],
    max_in_flight: usize,
    max_sse_streams: usize,
    max_connections: usize,
) -> Result<Limits> {
    let quarter = |total: usize| (total / 4).max(1);
    let per_identity_requests = section
        .per_identity_requests
        .unwrap_or_else(|| quarter(max_in_flight))
        .max(1);
    let per_identity_streams = section
        .per_identity_streams
        .unwrap_or_else(|| quarter(max_sse_streams))
        .max(1);
    let reserve_requests = section
        .reserve_requests
        .unwrap_or_else(|| quarter(max_in_flight))
        .max(1);
    let reserve_streams = section
        .reserve_streams
        .unwrap_or_else(|| quarter(max_sse_streams))
        .max(1);
    let defaults = CopyCaps::default();
    // A cap of zero would refuse every copy: it is said, not raised behind the administrator's back.
    let cap = |value: Option<usize>, key: &str, default: usize| match value {
        Some(0) => Err(bad(
            tr!(es: "{key} no puede ser 0", en: "{key} cannot be 0"),
        )),
        other => Ok(other.unwrap_or(default)),
    };
    let copies = CopyCaps {
        total: cap(section.copies, "[net.limits] copies", defaults.total)?,
        per_identity: cap(
            section.copies_per_identity,
            "[net.limits] copies_per_identity",
            defaults.per_identity,
        )?,
        wait: section.copy_wait_s.map_or(defaults.wait, |s| {
            Duration::from_secs(s.min(MAX_COPY_WAIT_S))
        }),
    };
    // A service leaves a place for the others (unless there is only one in all).
    let service_copies = copies.total.saturating_sub(1).max(1);
    let projects_per_identity = section.projects_per_identity.unwrap_or(20);
    let projects_quota_gb = section.projects_quota_gb.unwrap_or(200);
    let mut exempt: Vec<Exempt> = Vec::new();
    for i in section.identity {
        let names: Vec<String> = issuers
            .iter()
            .filter(|c| c.iss == i.issuer)
            .map(|c| c.name.clone())
            .collect();
        if names.is_empty() {
            return Err(bad(tr!(
                    es: "[[net.limits.identity]]: ningún [auth.issuers.*] tiene iss = \"{}\"",
                    en: "[[net.limits.identity]]: no [auth.issuers.*] has iss = \"{}\"",
                i.issuer
            )));
        }
        if i.client_id.is_empty() || i.sub.is_empty() {
            return Err(bad(msg!(
                es: "[[net.limits.identity]]: client_id y sub no pueden estar vacíos",
                en: "[[net.limits.identity]]: client_id and sub cannot be empty"
            )
            .get()));
        }
        if exempt
            .iter()
            .any(|e| e.sub == i.sub && e.client_id == i.client_id && e.issuers == names)
        {
            return Err(bad(tr!(
                    es: "[[net.limits.identity]]: {} está dos veces",
                    en: "[[net.limits.identity]]: {} appears twice",
                i.sub
            )));
        }
        exempt.push(Exempt {
            issuers: names,
            client_id: i.client_id,
            sub: i.sub,
            requests: i.requests.unwrap_or(per_identity_requests).max(1),
            streams: i.streams.unwrap_or(per_identity_streams).max(1),
            copies: cap(i.copies, "[[net.limits.identity]] copies", service_copies)?
                .min(service_copies),
            read_units_per_min: i.read_units_per_min.map(|n| n.max(1)),
            per_org_requests: i.per_org_requests.map(|n| n.max(1)),
            per_org_streams: i.per_org_streams.map(|n| n.max(1)),
            projects_per_identity: i.projects_per_identity.unwrap_or(projects_per_identity),
            projects_quota_gb: i.projects_quota_gb.unwrap_or(projects_quota_gb),
        });
    }
    // A stream holds its connection: half of those stay for everything else.
    let most_streams = (max_connections / 2).max(1);
    let (requests, streams) = if exempt.is_empty() {
        (max_in_flight, max_sse_streams.min(most_streams))
    } else {
        let (own_requests, own_streams) = exempt.iter().fold((0usize, 0usize), |(r, s), e| {
            (r.saturating_add(e.requests), s.saturating_add(e.streams))
        });
        let requests = max_in_flight
            .saturating_sub(own_requests)
            .max(reserve_requests);
        let streams = max_sse_streams
            .saturating_sub(own_streams)
            .max(reserve_streams);
        let all = own_streams.saturating_add(streams);
        if all > most_streams {
            return Err(bad(tr!(
                    es: "los flujos de [net.limits] suman {all}: sube max_connections a {} o más",
                    en: "the streams of [net.limits] add up to {all}: raise max_connections to {} or more",
                all.saturating_mul(2)
            )));
        }
        (requests, streams)
    };
    if section.copy_reads_per_identity == Some(0) {
        return Err(bad(msg!(
            es: "[net.limits] copy_reads_per_identity no puede ser 0",
            en: "[net.limits] copy_reads_per_identity cannot be 0"
        )
        .get()));
    }
    let copy_reads_per_identity = section.copy_reads_per_identity;
    let mut limits = Limits {
        copies,
        copy_reads_per_identity,
        requests,
        streams,
        per_identity_requests,
        per_identity_streams,
        per_ip_public: section.per_ip_public.unwrap_or(16).max(1),
        per_ip_requests: section.per_ip_requests.unwrap_or(requests / 2).max(1),
        per_ip_streams: section.per_ip_streams.unwrap_or(streams / 2).max(1),
        per_ip_connections: section
            .per_ip_connections
            .unwrap_or_else(|| (max_connections / 4).max(16).min(max_connections))
            .max(1),
        per_org_requests: section.per_org_requests.unwrap_or(requests / 2).max(1),
        per_org_streams: section.per_org_streams.unwrap_or(streams / 2).max(1),
        read_units_per_min: section.read_units_per_min.unwrap_or(6000).max(1),
        projects_per_identity,
        projects_quota_gb,
        projects_per_org: section.projects_per_org.unwrap_or(50),
        projects_per_org_quota_gb: section.projects_per_org_quota_gb.unwrap_or(500),
        projects_total: section.projects_total.unwrap_or(500),
        projects_total_quota_gb: section.projects_total_quota_gb.unwrap_or(2000),
        jobs: Default::default(),
        // A clone asks one thing at a time: 16 is an office cloning together, and far from the places
        // of the heavy reads.
        per_ip_outsider_reads: section
            .per_ip_outsider_reads
            .unwrap_or_else(|| quarter(requests).min(16))
            .max(1),
        // Eight people at the full rate of one (1000): a clone of 200 MiB is about 400 units.
        per_ip_outsider_units: section.per_ip_outsider_units.unwrap_or(8000).max(1),
        exempt,
    };
    // Los topes de la cola de `[tasks]`: los de `JobCaps` de jig salvo lo que diga el archivo.
    let jobs = &mut limits.jobs;
    for (said, cap) in [
        (section.jobs_waiting_per_identity, &mut jobs.per_identity),
        (section.jobs_waiting_per_project, &mut jobs.per_project),
        (section.jobs_waiting_total, &mut jobs.total),
        (section.jobs_waiting_bytes_total, &mut jobs.bytes_total),
    ] {
        if let Some(said) = said {
            *cap = said;
        }
    }
    Ok(limits)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn limits(extra: &str) -> Result<Limits> {
        let text = format!(
            "[net]\nlisten_http = \"127.0.0.1:0\"\npublic_url = \"https://motor.test\"\n\
                            [auth.issuers.a]\niss = \"https://emisor.test\"\naudience = \"https://motor.test\"\n\
                            jwks = \"file:///no/se/lee\"\n[net.limits]\n{extra}"
        );
        Ok(parse(&text, Path::new("."))?.unwrap().limits)
    }

    #[test]
    fn the_keys_of_the_queue_and_of_the_outsiders_reach_the_limits() {
        let l = limits(
            "jobs_waiting_per_identity = 1\njobs_waiting_per_project = 2\njobs_waiting_total = 3\n\
             jobs_waiting_bytes_total = 4\nper_ip_outsider_reads = 5\nper_ip_outsider_units = 6\n",
        )
        .unwrap();
        let j = l.jobs;
        assert_eq!(
            (j.per_identity, j.per_project, j.total, j.bytes_total),
            (1, 2, 3, 4)
        );
        assert_eq!((l.per_ip_outsider_reads, l.per_ip_outsider_units), (5, 6));
        assert_eq!(limits("").unwrap().per_ip_outsider_units, 8000);
    }

    #[test]
    fn the_cap_of_the_reads_of_a_copy_reaches_the_limits() {
        let l = limits("copy_reads_per_identity = 2\n").unwrap();
        assert_eq!(l.copy_reads_per_identity, Some(2));
        assert!(limits("copy_reads_per_identity = 0\n").is_err());
    }
}
