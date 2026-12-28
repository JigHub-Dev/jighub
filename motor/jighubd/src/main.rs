#![forbid(unsafe_code)]
//! `jighubd --home <carpeta> [--net-config <archivo>]`: el servidor de jighub en primer plano.
//!
//! Acepta los argumentos de `jigd` para poder ocupar su sitio (`--work`, `--read-timeout-ms`, `--max-connections`,
//! `--replan-limit`, `--activity-max-bytes`, `--idle-exit`), salvo `--dash`: el tablero es de la persona.
//! `--version` imprime `jig @N`. `JIG_DIE_WITH_PID=<pid>` (pruebas): sale cuando ese proceso deja de existir.
//! `--check [proyecto…]` no sirve: comprueba lo guardado y sale (`check.rs`).
//! `--definitions` tampoco sirve: es el proceso aparte en el que el buscador saca las definiciones (`Program`).
//! La red está apagada mientras `jigd.toml` no tenga `[net]`, y el buscador sin `JIGHUBD_CODE_SEARCH=true`.

mod check;

use std::ffi::{OsStr, OsString};
use std::os::unix::fs::MetadataExt;
use std::path::PathBuf;
use std::process::ExitCode;
use std::sync::Arc;
use std::time::Duration;

use find_engine::{Program, run_apart, serve_definitions};
use jighubd::buscador::Indices;
use jighubd::{Ajustes, Buscador, JIG_N, MARCA, Server, abrir, servir_red};

/// Lo que lanza el buscador para tener ese proceso: este mismo programa. En Linux por el que está corriendo, aunque una
/// actualización ya haya cambiado el archivo.
const DEFINICIONES: &str = "--definitions";

fn aparte() -> std::io::Result<Program> {
    let path = if cfg!(target_os = "linux") {
        PathBuf::from("/proc/self/exe")
    } else {
        std::env::current_exe()?
    };
    Ok(Program {
        path,
        args: vec![DEFINICIONES.into()],
    })
}

enum Orden {
    Version,
    Comprobar(PathBuf, Vec<String>),
    Servir(Box<Ajustes>, Option<Duration>),
}

fn number(args: &mut impl Iterator<Item = String>, flag: &str) -> Result<u64, String> {
    args.next()
        .ok_or(format!("{flag} necesita un valor"))?
        .parse()
        .map_err(|_| format!("{flag} necesita un número"))
}

fn parse_args() -> Result<Orden, String> {
    let mut home: Option<PathBuf> = None;
    let mut work: Option<PathBuf> = None;
    let mut ajustes = Ajustes::new(PathBuf::new(), PathBuf::new());
    let mut idle_exit = None;
    let mut comprobar: Option<Vec<String>> = None;
    let mut args = std::env::args().skip(1);
    while let Some(arg) = args.next() {
        match arg.as_str() {
            "--version" => return Ok(Orden::Version),
            "--check" => comprobar = Some(Vec::new()),
            "--home" => home = Some(args.next().ok_or("--home necesita un valor")?.into()),
            "--work" => work = Some(args.next().ok_or("--work necesita un valor")?.into()),
            "--read-timeout-ms" => {
                ajustes.read_timeout =
                    Duration::from_millis(number(&mut args, "--read-timeout-ms")?);
            }
            "--max-connections" => {
                ajustes.max_connections = number(&mut args, "--max-connections")? as usize;
            }
            "--replan-limit" => {
                ajustes.replan_limit = Some(number(&mut args, "--replan-limit")? as usize);
            }
            "--activity-max-bytes" => {
                ajustes.activity_max_bytes = Some(number(&mut args, "--activity-max-bytes")?);
            }
            "--idle-exit" => {
                let seconds = number(&mut args, "--idle-exit")?.max(1);
                idle_exit = Some(Duration::from_secs(seconds));
            }
            "--net-config" => {
                ajustes.net_config =
                    Some(args.next().ok_or("--net-config necesita un valor")?.into());
            }
            "--dash" => {
                return Err("--dash no existe en jighubd: el tablero es de jigd".to_string());
            }
            other => match comprobar.as_mut() {
                Some(proyectos) if !other.starts_with('-') => proyectos.push(other.to_string()),
                _ => return Err(format!("argumento desconocido: {other}")),
            },
        }
    }
    let user_home = std::env::var_os("HOME").map(PathBuf::from);
    let env = |name: &str| {
        std::env::var_os(name)
            .filter(|v| !v.is_empty())
            .map(PathBuf::from)
    };
    ajustes.home = home
        .or_else(|| env("JIG_HOME"))
        .or_else(|| user_home.clone().map(|h| h.join(".jig")))
        .ok_or("no se pudo determinar JIG_HOME")?;
    if let Some(proyectos) = comprobar {
        return Ok(Orden::Comprobar(ajustes.home, proyectos));
    }
    ajustes.work = work
        .or_else(|| env("JIG_WORK"))
        .or_else(|| user_home.map(|h| h.join("jig-work")))
        .ok_or("no se pudo determinar la carpeta de trabajo")?;
    Ok(Orden::Servir(Box::new(ajustes), idle_exit))
}

/// El interruptor del buscador de código.
fn encendido(valor: Option<OsString>) -> Result<bool, &'static str> {
    match valor.as_deref().map(OsStr::to_str) {
        None | Some(Some("" | "false")) => Ok(false),
        Some(Some("true")) => Ok(true),
        _ => Err("JIGHUBD_CODE_SEARCH es true o false"),
    }
}

/// Termina el proceso cuando `pid` ya no está. Se mira sin lanzar nada (`jigd` usa `kill -0`).
fn die_with(pid: u32) {
    std::thread::spawn(move || {
        loop {
            std::thread::sleep(Duration::from_secs(1));
            if jig_fs::process_identity(pid).is_none() {
                std::process::exit(0);
            }
        }
    });
}

/// Un servidor cuyo socket desapareció o cambió está vivo e inalcanzable, y tiene el cerrojo que impide arrancar otro:
/// acaba lo que sirve y sale con error, para que el servicio arranque uno que escuche. Copia de `jigd`.
fn watch_socket(server: &Arc<Server>, grace: Duration) {
    let identity = |server: &Server| {
        std::fs::symlink_metadata(server.socket_path())
            .ok()
            .map(|m| (m.dev(), m.ino()))
    };
    let bound = identity(server);
    let watched = Arc::clone(server);
    std::thread::spawn(move || {
        while bound.is_some() {
            std::thread::sleep(Duration::from_secs(2));
            // El que está parando borra él mismo su socket.
            if identity(&watched) != bound && !watched.draining() {
                eprintln!(
                    "jighubd: se perdió el socket {}: termina para que arranque otro que escuche",
                    watched.socket_path().display()
                );
                watched.drain(grace);
                std::process::exit(1);
            }
        }
    });
}

fn main() -> ExitCode {
    if std::env::args_os().skip(1).eq([DEFINICIONES]) {
        return match serve_definitions() {
            Ok(()) => ExitCode::SUCCESS,
            Err(_) => ExitCode::from(1),
        };
    }
    // Antes de cualquier hilo: lo que glibc retiene de la memoria liberada crece con sus arenas.
    jig_fs::limit_heap_arenas();
    let (ajustes, idle_exit) = match parse_args() {
        Ok(Orden::Servir(a, idle)) => (*a, idle),
        Ok(Orden::Comprobar(home, proyectos)) => return check::check(&home, &proyectos),
        Ok(Orden::Version) => {
            // El guion de empaquetado exige «jig @N»; sin número compilado dice «?» y no se empaqueta.
            println!("jig @{}", JIG_N.unwrap_or("?"));
            return ExitCode::SUCCESS;
        }
        Err(e) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(2);
        }
    };
    if let Some(pid) = std::env::var("JIG_DIE_WITH_PID")
        .ok()
        .and_then(|p| p.parse().ok())
    {
        die_with(pid);
    }
    if let Some(limit) = jig_fs::raise_nofile_limit() {
        eprintln!(
            "jighubd: descriptores de archivo: límite {} (antes {})",
            limit.soft, limit.before
        );
    }
    let grace = match jig_server::load_shutdown_grace(&ajustes.home, ajustes.net_config.as_deref())
    {
        Ok(v) => v,
        Err(e) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(1);
        }
    };
    let con_buscador = match encendido(std::env::var_os("JIGHUBD_CODE_SEARCH")) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(1);
        }
    };
    if con_buscador {
        match aparte() {
            Ok(programa) => run_apart(programa),
            Err(e) => {
                eprintln!("jighubd: {e}");
                return ExitCode::from(1);
            }
        }
    }
    eprintln!("jighubd: solo aloja ({MARCA})");
    let server = match abrir(&ajustes) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(1);
        }
    };
    let listener = match server.bind() {
        Ok(l) => l,
        Err(e) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(1);
        }
    };
    let socket = server.socket_path();
    // `SIGTERM` deja acabar lo que se está sirviendo; el socket se borra al salir.
    if let Err(e) = server.drain_on_termination(grace) {
        eprintln!("jighubd: no habrá parada ordenada: {e}");
    }
    eprintln!("jighubd: escuchando en {}", socket.display());
    watch_socket(&server, grace);
    let buscador =
        con_buscador.then(|| Arc::new(Indices::nuevo(&ajustes.home)) as Arc<dyn Buscador>);
    match servir_red(
        &server,
        &ajustes.home,
        ajustes.net_config.as_deref(),
        buscador,
    ) {
        Ok(None) => {}
        Ok(Some((https, http))) => {
            for (what, addr) in [("HTTPS", https), ("HTTP (proxy)", http)] {
                if let Some(addr) = addr {
                    eprintln!("jighubd: red {what} en {addr}");
                }
            }
        }
        Err(e) => {
            eprintln!("jighubd: {e}");
            return ExitCode::from(1);
        }
    }
    if let Some(limit) = idle_exit {
        let watched = Arc::clone(&server);
        std::thread::spawn(move || {
            loop {
                std::thread::sleep(
                    (limit / 4).clamp(Duration::from_millis(250), Duration::from_secs(5)),
                );
                if watched.idle_for() >= limit {
                    let _ = std::fs::remove_file(watched.socket_path());
                    watched.flush_activity();
                    std::process::exit(0);
                }
            }
        });
    }
    server.serve(listener);
    ExitCode::SUCCESS
}

#[cfg(test)]
mod pruebas {
    use super::*;

    #[test]
    fn el_buscador_solo_se_enciende_con_true() {
        let con = |v: Option<&str>| encendido(v.map(OsString::from));
        assert_eq!(con(None), Ok(false));
        assert_eq!(con(Some("")), Ok(false));
        assert_eq!(con(Some("false")), Ok(false));
        assert_eq!(con(Some("true")), Ok(true));
        for mala in ["1", "TRUE", "si", "true "] {
            assert!(con(Some(mala)).is_err(), "{mala}");
        }
    }
}
