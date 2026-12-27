# 10. Operations

How to install jighub on your own server, upgrade it, back it up and see that it is healthy. The exact commands for
a first install are in [README.md](../../README.md).

Related: [architecture](02-architecture.md), [engine](05-engine.md), [security](09-security.md).

## What runs

`docker-compose.yml` is the reference deployment.

| Service | What it does |
|---|---|
| `db` | PostgreSQL 17. All of jighub's data except files on disk. |
| `jigd` | The jig server. It holds the code and history. |
| `jighub` | Web, API and background jobs, one binary |
| `backup` | Scheduled backups |
| `s3`, `s3-init` | An S3 store, reserved for user files. jighub does not store files there yet. |
| `prometheus`, `grafana`, `alertmanager` | Optional, under the `observabilidad` profile |

`restaurar` is a one-shot service used only to restore. Published ports are bound to `127.0.0.1` by default.

Compose starts PostgreSQL with `wal_compression=lz4` and `checkpoint_timeout=15min`, to write less while indexing.
The official image supports lz4; one built without it does not start.

```mermaid
flowchart LR
  P[TLS proxy] --> H[jighub :8080]
  P -->|listed paths only| D[jigd :7080]
  H --> D
  H --> DB[(PostgreSQL)]
  BK[backup] --> DB
  BK --> V[(data volumes)]
  H --> V
  D --> V
```

The repository publishes no images. You build them, or push your own to a registry.
Other ways to deploy are in `deploy/coolify/docker-compose.yml` and `deploy/helm/jighub`. The Helm chart states that
it has been validated but not installed on a cluster; the tested path is compose.

## Install

`JIG_SRC=/path/to/jig deploy/instalar.sh` creates `.env` with new secrets (mode 600), builds the jigd image from
your copy of the jig code, starts the services and waits until `/listo` answers. Running it again leaves an existing
`.env` alone. It needs Docker, and python3 to create `.env`.

Choose the public address before creating accounts:

- `jig` on other machines connects only over `https://`. Pass `--url` and `--jigd-url`, and put a TLS proxy on the
  same server. `deploy/Caddyfile.ejemplo` shows one.
- Passkeys are bound to the address. Changing it later is not solved.
- With an IP address instead of a name there are no passkeys. Use GitHub, Google or SSO, and create the owner with
  `jighub admin crear-dueno`.

Then register the first account at `/registro`: it owns the instance, and registration closes. While there is no account,
that page asks for a setup code that the server writes to its log at start (`jighub admin codigo-registro` prints it again).

## Start-up checks

Before writing anything, `jighub serve` (and the `admin` commands that write) stop if the database has no account but the
data folder belonged to an installation that had one (file `instalacion-con-cuentas`), or if something in the database is
encrypted and neither the current nor the previous key opens any of it (`internal/arranque`). Explicit exits:
`jighub admin empezar-de-cero --confirmar` and `jighub admin clave-perdida --confirmar`.

`jighub admin comprobar-arranque` runs those checks (and the settings and database role ones) without migrating, creating
a key or serving, so the new version can be asked before the running one is stopped.

Settings are environment variables; `deploy/.env.example` lists them with comments. Without SMTP settings, email
features do not send.

On Linux, `jigd` and `jig` need glibc 2.39 or later (Ubuntu 24.04).

## Upgrade

```sh
git rev-parse HEAD     # note where you are
git pull
JIG_SRC=/path/to/jig deploy/construir-jigd.sh   # only if there is a new jig
deploy/actualizar.sh
```

`deploy/actualizar.sh` backs up, tags the running images so you can return to them, builds or pulls the new ones,
checks that the engine matches, recreates the containers and waits for `/listo`. Expect a short interruption.
It does not touch `.env`: compare it with `deploy/.env.example` for new variables.

- Database migrations run at start and only move forward (goose, then the River queue). One process migrates at a time.
  jighub does not listen until they finish; the Helm chart allows an hour for this before restarting it
  ([what you see meanwhile](../ACTUALIZAR.md#mientras-migra)).
- If a pending migration would break the previous version while it is still serving, jighub changes nothing and asks
  you to stop the old one first (`internal/db`, `internal/migcheck`).
- A migration that removes a feature fails, deleting nothing, if its tables still hold rows. Those for planning
  boards and snippets do: delete that data with the previous version, then upgrade again.
- `jighub admin migraciones-pendientes` lists what is pending.

To go back you need the old images and the old data: check out the noted commit, run the commands the script
printed, and restore the backup it took. What was written after the upgrade is lost.

With prebuilt images, set `JIGHUB_IMAGE`, `JIGD_IMAGE` and `BACKUP_IMAGE` in `.env` and run the same script.

## Engine

jighub talks to `jigd` by default. `motor/` holds `jighubd`, jighub's own server, meant to take its place
([engine](05-engine.md)). It is not the default. `JIGHUB_MOTOR=jighubd deploy/construir-jigd.sh` builds an image with
it. Changing engine requires both to be built from the same jig release point.

## Backups

The `backup` service runs daily at `BACKUP_HORA` (03:17 UTC by default). Each backup is one folder with a
`MANIFEST.sha256`, checked after writing. It contains:

- a PostgreSQL dump;
- the jigd store, copied with `jig backup` project by project, without stopping jigd;
- jighub's data folder, without caches and temporary files;
- the S3 files, when S3 is configured.

| Setting | Effect |
|---|---|
| `BACKUP_KEEP` (14) | How many to keep. Never fewer than 2 good ones. |
| `BACKUP_MIN_FREE_PCT` (15) | Disk that must stay free |
| `BACKUP_ENSAYO_DIAS` (7) | How often the newest backup is restored into a temporary database and checked; 0 is never |
| `BACKUP_VERIFICAR` (0) | 1: after every backup, restore it aside and compare rows and files |
| `OFFSITE_*` | Also copy each backup to another S3 store |
| `BACKUP_HEARTBEAT_URL` | Called after each good backup |
| `BACKUP_PATH` | Where backups are written (a volume by default) |

```sh
deploy/respaldar.sh            # one backup now
deploy/respaldar.sh list
deploy/probar-restauracion.sh  # restore test, without stopping anything
```

Keep a copy of `.env` somewhere else: it holds `JIGHUB_SECRET_KEY`, which you need to read encrypted data after a
restore. Backups on the same server do not protect against losing the server: set `OFFSITE_*` or copy them out.

The web can also ask for a backup, at `/admin/respaldos`.

## Restore

```sh
deploy/restaurar.sh            # the latest
deploy/restaurar.sh jighub-YYYYMMDDTHHMMSSZ --solo db
```

The script says what will be lost and since when, and asks you to type a confirmation before stopping anything. It
then stops jighub, jigd and the backup service, restores, and starts them again. `--solo db|jigd|datos|s3` restores
one part. The previous jigd home is kept aside. Projects that had been deleted for good stay closed after a restore.

## Health

| Endpoint or command | Answers |
|---|---|
| `/listo` | Can it serve: database, jigd, queue, not shutting down. 503 if not. Includes the version. |
| `/salud` | State of database and jigd (503 if either is down), plus queue, backup and disk state. A full disk alone never turns it into a 503: restarting frees no space |
| `/salud/vivo` | 200 while the process serves requests; looks at nothing else (Helm liveness) |
| `/metrics` | Prometheus text. With `JIGHUB_METRICS_TOKEN`, needs it as a bearer token; without it, only direct private-network callers. |
| `jighub healthcheck` | For container probes |
| `jighub admin comprobar` | Configuration check: ok, warning or bad, with what is missing |
| `jighub admin integridad [--sumas]` | Compares the database with what is on disk and in jigd. Read only. |

In compose, run admin commands with `docker compose exec jighub /usr/local/bin/jighub admin ...`.

jighub also watches itself (`internal/salud`): database, jigd, queue, late or failed backups, disk, memory,
certificate, mail and jobs. It shows the result in `/admin` and can alert by email or `JIGHUB_ALERT_WEBHOOK_URL`,
so Prometheus is not required. `JIGHUB_HEARTBEAT_URL` feeds an external monitor.

For Prometheus and Grafana, start the profile: `docker compose --profile observabilidad up -d`. Change the default
`GRAFANA_ADMIN_PASSWORD` first. Rules and dashboards are in `deploy/observabilidad`.

## Day-to-day commands

| Command | Use |
|---|---|
| `jighub admin mantenimiento activar` / `quitar` | Read-only mode for planned work |
| `jighub admin enlace <user>` | One-time sign-in link for someone locked out |
| `jighub admin cerrar-sesiones <user>` | Close sessions (`--con-tokens` also revokes tokens) |
| `jighub admin rotar-claves` | Rotate token signing keys |
| `jighub admin rotar-secreto` | Move encrypted data to a new master key |
| `jighub admin codigo-registro` | Address and setup code for the first account |
| `jighub admin comprobar-arranque` | Whether this binary would start with these settings; writes nothing |
| `jighub admin topes` | Installation-wide limits on visibility and token age |
| `jighub admin retencion` | How long records are kept |

## Single organization or cloud

`JIGHUB_MODE` is `single` by default and serves one company. `cloud` adds isolated organizations and has stricter
start-up requirements ([security](09-security.md)).
