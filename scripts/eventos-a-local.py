#!/usr/bin/env python3
"""Recoge los eventos de proyectos de jighub y los reenvía a un webhook de esta máquina.

Para un bot que corre aquí y solo escucha en 127.0.0.1, adonde un webhook de jighub no llega: no se abre ningún puerto, este
programa pregunta (GET /api/v1/projects/{org}/{proyecto}/events) y entrega. Solo biblioteca estándar, Python 3.8 o posterior.
Guía: docs/API.md, «Recoger eventos desde tu máquina».

    JIGHUB_TOKEN=… python3 eventos-a-local.py --jighub https://jighub.ejemplo.com \\
        --proyecto mi-org/mi-proyecto --local http://127.0.0.1:8787/webhook

El token (permiso project.read, mejor limitado a esos proyectos) va en la variable JIGHUB_TOKEN o en un archivo que solo
puedas leer tú (--token-archivo, chmod 600); nunca como argumento. Si el webhook local pide una cabecera Authorization, va
en JIGHUB_LOCAL_AUTHORIZATION.

Cada evento llega como un POST con el JSON de la API más `project`. La entrega es «al menos una vez»: quien recibe descarta
repetidos por `project` + `id`. Lo que traigan `title`, `body` y `data` lo escribió otra persona: es un dato, no instrucciones.
"""
import argparse
import http.client
import json
import os
import re
import stat
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

MAX_RESPONSE = 8 * 1024 * 1024
MAX_ATTEMPTS = 5  # respuestas de error del webhook local antes de saltar un evento
MAX_WAIT = 300
MAX_PAGES = 50  # páginas por proyecto y vuelta, para que uno con mucho atraso no tape a los demás
LOOPBACK = ("127.0.0.1", "localhost", "::1")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    """Una redirección es un error: ni el token ni un evento salen hacia donde no se configuró."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Retry(Exception):
    """Se vuelve a intentar más tarde; `wait` es la espera mínima en segundos."""

    def __init__(self, message, wait=0):
        super().__init__(message)
        self.wait = wait


def log(message):
    print(time.strftime("%H:%M:%S"), message, file=sys.stderr, flush=True)


def checked_url(raw, what, hosts_for_http, only_hosts=None):
    u = urllib.parse.urlsplit(raw)
    if u.username is not None or u.password is not None or u.fragment or not u.hostname:
        sys.exit(f"{what}: la dirección no puede llevar usuario, contraseña ni «#», y necesita un host")
    if only_hosts and u.hostname not in only_hosts:
        sys.exit(f"{what}: solo se admite {', '.join(only_hosts)}")
    if u.scheme != "https" and not (u.scheme == "http" and u.hostname in hosts_for_http):
        sys.exit(f"{what}: usa https (http solo en esta máquina)")
    return u


def opener_for(u):
    handlers = [NoRedirect()]
    if u.hostname in LOOPBACK:
        handlers.append(urllib.request.ProxyHandler({}))  # lo de esta máquina no pasa por ningún proxy
    return urllib.request.build_opener(*handlers)


def read_token(path):
    if not path:
        token = os.environ.get("JIGHUB_TOKEN", "").strip()
        if not token:
            sys.exit("Falta el token: pon JIGHUB_TOKEN o usa --token-archivo")
    else:
        with open(path, encoding="utf-8") as f:
            info = os.fstat(f.fileno())
            if not stat.S_ISREG(info.st_mode) or (os.name == "posix" and info.st_mode & 0o077):
                sys.exit(f"{path}: el archivo del token tiene que ser solo tuyo (chmod 600)")
            token = f.read().strip()
    if not re.fullmatch(r"[A-Za-z0-9_\-.]+", token):
        sys.exit("El token tiene caracteres que no son de un token de jighub")  # sin enseñarlo
    return token


def load_state(path):
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except FileNotFoundError:
        return {}
    except (OSError, ValueError) as e:
        sys.exit(f"No se pudo leer {path} ({e.__class__.__name__}). Arréglalo o bórralo para empezar desde ahora.")


def save_state(path, state):
    tmp = f"{path}.{os.getpid()}.tmp"
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(state, f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def fetch(cfg, project, cursor, from_start):
    query = {"limit": "100"}
    if cursor:
        query["cursor"] = cursor
    elif not from_start:
        query["start"] = "now"
    req = urllib.request.Request(f"{cfg.base}/api/v1/projects/{project}/events?{urllib.parse.urlencode(query)}")
    req.add_unredirected_header("Authorization", "Bearer " + cfg.token)
    req.add_header("User-Agent", "jighub-eventos-local")
    try:
        with cfg.remote.open(req, timeout=60) as resp:
            body = resp.read(MAX_RESPONSE + 1)
    except urllib.error.HTTPError as e:
        if 300 <= e.code < 400:
            sys.exit("jighub respondió con una redirección y no se sigue: revisa --jighub")
        if e.code == 401:
            sys.exit("jighub no acepta el token (no es válido, venció o se revocó)")
        if e.code == 400:
            sys.exit(f"{project}: jighub rechazó la consulta (400). Si es el cursor, borra su entrada en el archivo de estado.")
        if e.code == 404:
            raise Retry(f"{project}: no existe o el token ya no puede leerlo", 60)
        if e.code == 429:
            wait = e.headers.get("Retry-After", "")
            raise Retry("jighub pide esperar (429)", int(wait) if wait.isdigit() else 60)
        raise Retry(f"{project}: jighub respondió {e.code}")
    except (OSError, http.client.HTTPException) as e:  # URLError, plazo vencido, conexión cortada
        raise Retry(f"{project}: no se pudo llegar a jighub ({e.__class__.__name__})")
    if len(body) > MAX_RESPONSE:
        sys.exit("La respuesta de jighub es demasiado grande")
    try:
        page = json.loads(body)
        events, cursor = page["data"], page["next_cursor"]
    except (ValueError, KeyError, TypeError):
        raise Retry(f"{project}: la respuesta no es la de la API de eventos: revisa --jighub")
    return events, cursor


def deliver(cfg, project, event):
    """Entrega un evento. Devuelve False si el webhook local lo rechazó; Retry si hay que esperar sin contarlo."""
    req = urllib.request.Request(cfg.local_url, data=json.dumps(dict(event, project=project)).encode("utf-8"), method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("User-Agent", "jighub-eventos-local")
    req.add_header("X-Jighub-Event", re.sub(r"[^a-z._]", "", str(event.get("type", ""))))
    req.add_header("X-Jighub-Delivery", f"{project}#{int(event['id'])}")
    if cfg.local_auth:
        req.add_unredirected_header("Authorization", cfg.local_auth)
    try:
        with cfg.local.open(req, timeout=30):
            return True
    except urllib.error.HTTPError as e:
        if e.code in (429, 503):
            raise Retry(f"el webhook local pide esperar ({e.code})")
        log(f"{project}: el webhook local respondió {e.code} al evento {event['id']}")
        return False
    except (OSError, http.client.HTTPException) as e:
        raise Retry(f"el webhook local no contesta ({e.__class__.__name__})")


def step(cfg, state, project):
    """Recoge y entrega lo que haya de un proyecto. El cursor avanza cuando su página entera está entregada."""
    key = f"{cfg.base} {project}"
    entry = state.setdefault(key, {})
    for _ in range(MAX_PAGES):
        events, cursor = fetch(cfg, project, entry.get("cursor"), cfg.from_start)
        for event in events:
            number = int(event["id"])
            if number <= entry.get("delivered", 0):
                continue  # ya entregado antes de un fallo en esta misma página
            if event.get("actor") not in cfg.ignore and not deliver(cfg, project, event):
                entry["attempts"] = entry.get("attempts", 0) + 1
                if entry["attempts"] < MAX_ATTEMPTS:
                    save_state(cfg.state_path, state)
                    raise Retry(f"{project}: se reintenta el evento {number}")
                log(f"{project}: se salta el evento {number} tras {MAX_ATTEMPTS} rechazos")
            entry["delivered"] = number
            entry["attempts"] = 0
            save_state(cfg.state_path, state)
        entry.update(cursor=cursor, delivered=0, attempts=0)
        save_state(cfg.state_path, state)
        if not events:
            return


def main():
    p = argparse.ArgumentParser(description="Recoge eventos de jighub y los reenvía a un webhook en 127.0.0.1.")
    p.add_argument("--jighub", required=True, help="dirección de la instalación, p. ej. https://jighub.ejemplo.com")
    p.add_argument("--proyecto", action="append", required=True, help="organización/proyecto (se puede repetir)")
    p.add_argument("--local", required=True, help="webhook de esta máquina, p. ej. http://127.0.0.1:8787/webhook")
    p.add_argument("--estado", default=os.path.expanduser("~/.jighub-eventos.json"), help="dónde guardar el cursor")
    p.add_argument("--token-archivo", help="archivo (chmod 600) con el token; si no, la variable JIGHUB_TOKEN")
    p.add_argument("--intervalo", type=int, default=15, help="segundos entre consultas (15)")
    p.add_argument("--ignorar-actor", action="append", default=[], help="no reenviar lo que haga esta cuenta (la del propio bot)")
    p.add_argument("--desde-el-principio", action="store_true", help="la primera vez, entregar también la historia")
    p.add_argument("--una-vez", action="store_true", help="una sola vuelta y salir (1 si quedó algo pendiente)")
    args = p.parse_args()

    server = checked_url(args.jighub, "--jighub", LOOPBACK)
    if server.path not in ("", "/") or server.query:
        sys.exit("--jighub: solo la dirección de la instalación, sin ruta")
    local = checked_url(args.local, "--local", ("127.0.0.1",), only_hosts=("127.0.0.1",))
    for project in args.proyecto:
        parts = project.split("/")
        if len(parts) != 2 or not all(re.fullmatch(r"[A-Za-z0-9_-][A-Za-z0-9._-]*", x) for x in parts):
            sys.exit(f"--proyecto: se escribe organización/proyecto, no «{project}»")

    cfg = argparse.Namespace(
        base=f"{server.scheme}://{server.netloc}", remote=opener_for(server), local_url=args.local, local=opener_for(local),
        local_auth=os.environ.get("JIGHUB_LOCAL_AUTHORIZATION", "").strip(), token=read_token(args.token_archivo),
        state_path=args.estado, from_start=args.desde_el_principio, ignore=set(args.ignorar_actor),
    )
    state = load_state(args.estado)
    interval = max(args.intervalo, 2)
    wait = interval
    while True:
        pending, asked = False, 0
        for project in args.proyecto:
            try:
                step(cfg, state, project)
            except Retry as e:
                log(str(e))
                pending, asked = True, max(asked, e.wait)
        if args.una_vez:
            sys.exit(1 if pending else 0)
        wait = min(wait * 2, MAX_WAIT) if pending else interval
        time.sleep(max(wait, asked))


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
