#!/bin/sh
# Arranque de jigd en contenedor: escribe jigd.toml desde variables de entorno, espera las claves públicas de jighub y sirve.
# El motor es el que traiga la imagen: jighubd (deploy/construir-jigd.sh con JIGHUB_MOTOR=jighubd) o, si no, jigd.
#   JIGD_MOTOR         jigd o jighubd: el que se espera (lo pone Helm, que publica rutas según él); con otro no arranca.
#   JIGD_VOLVER_A_JIGD para volver de jighubd a jigd sobre los mismos datos: el código que el propio arranque dice al negarse.
#   JIGD_PUBLIC_URL    lo que ven los clientes de jigd (htu de DPoP y audience del token). Obligatoria.
#   JIGHUB_BASE_URL    emisor (iss) de los tokens: la dirección pública de jighub. Obligatoria.
#   JIGD_JWKS_MODE     file (por omisión) o url. file: un bucle baja las claves públicas de jighub (JIGD_JWKS_FETCH, por la red interna,
#                      aunque sea HTTP) a un archivo que jigd relee; sirve igual con localhost que con dominio. url: jigd las baja él
#                      mismo de JIGD_JWKS_URL, que debe ser https (por omisión <JIGHUB_BASE_URL>/.well-known/jwks.json).
#   JIGD_JWKS_FETCH    URL interna de las claves (por omisión http://jighub:8080/.well-known/jwks.json)
#   JIGD_JWKS_WAIT_S   segundos que espera a jighub al arrancar (por omisión 180): jigd no arranca si las claves no están
#   JIGD_HOST_ONLY     true (por omisión): jigd solo aloja y no ejecuta comandos de ningún jig.toml; las pruebas van en
#                      runners. false: jigd ejecuta aquí, con su usuario, lo que diga el jig.toml de cualquiera que pueda
#                      escribir en un proyecto. Solo si confías en todos ellos (docs/ABRIR-REGISTRO.md §1).
#   JIGD_TRUSTED_PROXIES direcciones o redes, separadas por comas, de las que se cree X-Forwarded-For (por omisión las
#                      privadas). Si tienes un proxy delante de jigd, la suya tiene que estar.
#   JIGHUB_LAND_MAX_MB   lo más que trae un cambio o una subida de git, en MB ([intake] land_max_mb; sin ella, el de jig).
#                        jighub recibe la misma variable para decirlo en sus páginas.
#   JIGD_DISK_FULL_FILE  archivo que, mientras exista, para las subidas a jigd ([intake] disk_full_file). Vacía: disco-lleno,
#                        junto a jigd.toml, que pone este arranque desde el 80 % de ese disco y quita al bajar del 78 %. Otra
#                        ruta: la marcas tú. off: sin freno.
#   JIGD_HISTORY_PENDING_MB  lo que una cuenta puede tener a medio subir entre todos sus proyectos (por omisión 2048).
#   JIGD_STAGING_SLACK_MB    lo que una subida puede pasar, como mínimo, de la cuota de su proyecto (por omisión 512).
set -eu

HOME_DIR="${JIG_HOME:-/data/home}"
WORK_DIR="${JIGD_WORK:-/data/work}"
CONF="${JIGD_CONFIG:-/data/jigd.toml}"
JWKS="${JIGD_JWKS_FILE:-/data/jwks.json}"
FETCH="${JIGD_JWKS_FETCH:-http://jighub:8080/.well-known/jwks.json}"
MODE="${JIGD_JWKS_MODE:-file}"

if [ "${1:-}" = "healthcheck" ]; then
  # `jig health`: 0 sano, 1 atención (por ejemplo, sin respaldos todavía), 2 crítico o jigd caído. Solo el 2 cuenta como caído.
  rc=0
  JIG_HOME="$HOME_DIR" jig health >/dev/null 2>&1 || rc=$?
  [ "$rc" -le 1 ]
  exit $?
fi

MOTOR=jigd
! command -v jighubd >/dev/null 2>&1 || MOTOR=jighubd
if [ -n "${JIGD_MOTOR:-}" ] && [ "$JIGD_MOTOR" != "$MOTOR" ]; then
  echo "jigd: se esperaba $JIGD_MOTOR y esta imagen trae $MOTOR: no arranca" >&2
  exit 1
fi

# jighubd que sale con error lo vuelve a arrancar Docker (o el kubelet), con tope: al sexto arranque fallido en 5 minutos se
# queda quieto y sin salud, para que una configuración mala no quede en bucle. Uno que aguanta 60 s borra la cuenta.
ARRANQUES="$(dirname "$CONF")/arranques-de-jighubd"
if [ "$MOTOR" = jighubd ]; then
  ahora=$(date +%s)
  { [ ! -f "$ARRANQUES" ] || awk -v desde=$((ahora - 300)) '$1 > desde' "$ARRANQUES"; echo "$ahora"; } >"$ARRANQUES.tmp"
  mv -f "$ARRANQUES.tmp" "$ARRANQUES"
  if [ "$(wc -l <"$ARRANQUES")" -gt 5 ]; then
    rm -f "$ARRANQUES"
    echo "jigd: jighubd lleva 5 arranques fallidos en 5 minutos: no se reintenta. Arregla la causa (arriba) y recrea el contenedor" >&2
    exec sleep infinity
  fi
fi

# Qué motor sirvió estos datos la última vez («motor @N código»). Cambiar de motor pide el mismo @N de jig (uno anterior puede
# no leer lo que escribió el otro), y volver de jighubd a jigd, además, que alguien lo confirme: nunca pasa al actualizar.
MARCA_MOTOR="$(dirname "$CONF")/motor"
N=$("$MOTOR" --version 2>/dev/null </dev/null | sed -n 's/.*@\([0-9][0-9]*\).*/\1/p')
antes="" antes_n="" codigo=""
[ ! -f "$MARCA_MOTOR" ] || read -r antes antes_n codigo <"$MARCA_MOTOR" || true
if [ "$antes" != "$MOTOR" ]; then
  if [ -n "$antes" ]; then
    if [ -z "$N" ] || [ "$N" != "$antes_n" ]; then
      echo "jigd: estos datos los sirve $antes de jig @$antes_n y esta imagen trae $MOTOR de jig @${N:-?}: tienen que ser el mismo @N" >&2
      exit 1
    fi
    if [ "$MOTOR" = jigd ] && [ "${JIGD_VOLVER_A_JIGD:-}" != "$codigo" ]; then
      echo "jigd: estos datos los sirve jighubd y esta imagen trae jigd: no se vuelve sin confirmarlo. Si de verdad quieres volver, pon JIGD_VOLVER_A_JIGD=$codigo y repite" >&2
      exit 1
    fi
  fi
  codigo=$(date -u +%Y%m%dT%H%M%SZ)
fi

: "${JIGD_PUBLIC_URL:?define JIGD_PUBLIC_URL}"
: "${JIGHUB_BASE_URL:?define JIGHUB_BASE_URL}"
HOST_ONLY="${JIGD_HOST_ONLY:-true}"
case "$HOST_ONLY" in true | false) ;; *) echo "jigd: JIGD_HOST_ONLY es true o false, no «${HOST_ONLY}»" >&2; exit 1 ;; esac

mkdir -p "$HOME_DIR" "$WORK_DIR"
ISS=$(printf %s "$JIGHUB_BASE_URL" | sed 's:/*$::')
PUB=$(printf %s "$JIGD_PUBLIC_URL" | sed 's:/*$::')

# Un jigd rechaza las claves que no conoce y no arranca: cada bloque se escribe solo si su binario lo entiende.
conoce() { grep -qa "$1" "$(command -v "$MOTOR")"; }
# De un jighubd se exige que no ejecute comandos y que conozca todos los topes y frenos (la lista de jighub-servidor.sh): sin
# alguno arrancaría sin él y sin decir nada.
if [ "$MOTOR" = jighubd ]; then
  faltan=""
  for m in jighubd:no-ejecuta-comandos-de-proyecto per_identity_requests projects_total_quota_gb max_dpop_proofs group_claim \
    projects_per_identity trust_own_org_runners land_max_mb apply_max files_per_project public_reads public_reads_include_private \
    disk_full_file history_upload_ttl_s history_pending_per_identity_mb staging_slack_mb manifest_cache_mb; do
    conoce "$m" || faltan="$faltan $m"
  done
  [ -z "$faltan" ] || { echo "jigd: este jighubd no conoce:$faltan. No arranca" >&2; exit 1; }
fi
# Desde jig 304 las lecturas sin cuenta de proyectos públicos vienen encendidas: se apagan siempre. Un jigd anterior no
# arranca con la clave.
LECTURAS=""
if conoce public_reads; then LECTURAS="public_reads = false"; fi
NET_LIMITS=""
NET_EXTRA=""
if conoce per_identity_requests; then
  PROXIES=$(printf %s "${JIGD_TRUSTED_PROXIES:-127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7}" |
    tr -d ' ' | sed 's/,/", "/g')
  NET_EXTRA="trusted_proxies = [\"$PROXIES\"]
max_connections = 2560
max_in_flight = 256
max_sse_streams = 1152"
  # jighub usa un solo token para todos sus proyectos, con un flujo de eventos por cada uno.
  NET_LIMITS="
[net.limits]
per_identity_requests = 32
per_identity_streams = 16
reserve_requests = 32
reserve_streams = 16
per_ip_public = 16
per_ip_requests = 80
per_ip_streams = 64

[[net.limits.identity]]
issuer = \"$ISS\"
client_id = \"jighub-server\"
sub = \"jighub\"
requests = 96
streams = 1024"
  # jighub crea todos los proyectos con su identidad: sin esto jigd la deja en 20 (y en 200 GB) en toda la instalación.
  if conoce projects_per_identity; then
    NET_LIMITS="$NET_LIMITS
projects_per_identity = 500
projects_quota_gb = 2000"
  fi
fi
# Solo para un jig con límites por identidad: el mismo que ya no escribe fuera de su almacén con un árbol con «../».
INTAKE=""
if conoce per_identity_requests; then
  LAND_MAX="${JIGHUB_LAND_MAX_MB:-}"
  case "$LAND_MAX" in *[!0-9]* | 0*) echo "jigd: JIGHUB_LAND_MAX_MB es un número de MB mayor que 0, no «${LAND_MAX}»" >&2; exit 1 ;; esac
  if [ -n "$LAND_MAX" ] && conoce land_max_mb; then
    INTAKE="
[intake]
land_max_mb = $LAND_MAX"
  fi
fi

# Las subidas de git entran de una en una (dos a la vez pueden agotar la memoria); la que espera lo lee en su terminal.
if conoce apply_max; then
  [ -n "$INTAKE" ] || INTAKE="
[intake]"
  INTAKE="$INTAKE
apply_max = 1"
fi

# Tope de archivos por proyecto (JIGHUB_MAX_FILES; sin ella, el de jig): jighub recibe el mismo valor y lo dice en la web.
MAX_FILES="${JIGHUB_MAX_FILES:-}"
case "$MAX_FILES" in *[!0-9]* | 0*) echo "jigd: JIGHUB_MAX_FILES es un número mayor que 0, no «${MAX_FILES}»" >&2; exit 1 ;; esac
# [quota] va detrás de la última clave de [intake]: se guarda aparte y se añade al final.
QUOTA=""
if [ -n "$MAX_FILES" ] && conoce files_per_project; then
  [ -n "$INTAKE" ] || INTAKE="
[intake]"
  INTAKE="$INTAKE
entries_per_commit = $MAX_FILES"
  QUOTA="

[quota]
files_per_project = $MAX_FILES"
fi

# Ajustes de jig 309. Uno anterior no arranca con ellos. Sin variable, lo que ya ponga jigd.toml se queda.
puesto() { sed -n "/^[[:space:]]*$1[[:space:]]*=/{s/^[^=]*=[[:space:]]*//p;q;}" "$CONF" 2>/dev/null || true; }
intake() { # clave valor
  [ -n "$INTAKE" ] || INTAKE="
[intake]"
  INTAKE="$INTAKE
$1 = $2"
}
mb() { # variable clave por_omisión
  eval "v=\${$1:-}"
  case "$v" in *[!0-9]* | 0?*) echo "jigd: $1 es un número de MB, no «${v}»" >&2; exit 1 ;; esac
  [ -n "$v" ] || v=$(puesto "$2")
  intake "$2" "${v:-$3}"
}
! conoce history_pending_per_identity_mb || mb JIGD_HISTORY_PENDING_MB history_pending_per_identity_mb 2048
! conoce staging_slack_mb || mb JIGD_STAGING_SLACK_MB staging_slack_mb 512
MARCA="$(dirname "$CONF")/disco-lleno"
if conoce disk_full_file; then
  DISK_FILE="${JIGD_DISK_FULL_FILE:-$(puesto disk_full_file | tr -d '"')}"
  DISK_FILE="${DISK_FILE:-$MARCA}"
  if [ "$DISK_FILE" != off ]; then
    intake disk_full_file "\"$DISK_FILE\""
    # Aquí no hay vigilante del servidor: la marca de jigd la pone y la quita este bucle, que acaba con jigd (su mismo pid).
    if [ "$DISK_FILE" = "$MARCA" ]; then
      (while kill -0 "$$" 2>/dev/null; do
        uso=$(df -P "$HOME_DIR" | awk 'NR == 2 { sub("%", "", $5); print $5 }') || uso=0
        if [ "${uso:-0}" -ge 80 ]; then : >"$MARCA"; elif [ "${uso:-0}" -lt 78 ]; then rm -f "$MARCA"; fi
        sleep 60
      done) >/dev/null 2>&1 &
    fi
  fi
else
  echo "jigd: este jig no conoce disk_full_file: con el disco lleno sigue aceptando subidas" >&2
fi

# Dos runners de la misma organización cuentan como dos ejecutores, como en el servidor Ubuntu. Un jigd anterior no
# arranca con la clave: solo se escribe si la conoce.
TRUST_RUNNERS=""
if conoce trust_own_org_runners; then TRUST_RUNNERS="trust_own_org_runners = true"; fi

# El grupo de cada quien (sus runners) va en el claim «group» del token. Un jigd anterior no arranca con la clave: al volver
# a su imagen corre su entrypoint, que no la escribe.
GROUP_CLAIM=""
if conoce group_claim; then GROUP_CLAIM='group_claim = "group"'; fi

# jigd se detiene si las claves de jighub no se pueden leer al arrancar: se esperan (jighub arranca en paralelo).
fetch_jwks() {
  curl -fsS -m 5 "$FETCH" -o "$JWKS.tmp" && [ -s "$JWKS.tmp" ] && mv -f "$JWKS.tmp" "$JWKS"
}
if [ "$MODE" = file ]; then
  n=0
  max="${JIGD_JWKS_WAIT_S:-180}"
  until fetch_jwks 2>/dev/null; do
    n=$((n + 1))
    if [ "$n" -gt "$max" ]; then echo "jigd: no pude bajar las claves de $FETCH en ${max}s: ¿arrancó jighub?" >&2; exit 1; fi
    [ "$n" = 1 ] && echo "jigd: esperando las claves de jighub en $FETCH" >&2
    sleep 1
  done
  JWKS_SPEC="file://$JWKS"
  # Rotación: jighub publica la clave nueva y la vieja 24 h más; el bucle las trae cada minuto (jigd relee el archivo al ver un kid nuevo).
  ( while sleep 60; do fetch_jwks 2>/dev/null || true; done ) &
else
  JWKS_SPEC="${JIGD_JWKS_URL:-$ISS/.well-known/jwks.json}"
fi

cat > "$CONF" <<TOML
# Generado por el entrypoint desde variables de entorno en cada arranque: no lo edites, cambia las variables.
[net]
listen_http = "0.0.0.0:7080"
behind_proxy = true
public_url = "$PUB"
$LECTURAS
$NET_EXTRA
$NET_LIMITS

[server]
host_only = $HOST_ONLY
$TRUST_RUNNERS
$INTAKE$QUOTA

[auth]
approvers = "${JIGD_APPROVERS:-human}"

[auth.issuers.principal]
iss = "$ISS"
audience = "$PUB"
jwks = "$JWKS_SPEC"
algs = ["Ed25519"]
dpop = "${JIGD_DPOP:-required}"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
$GROUP_CLAIM
TOML

echo "jigd: sirviendo $HOME_DIR (trabajo $WORK_DIR) con red en 0.0.0.0:7080, emisor $ISS" >&2
# glibc abre una reserva de memoria por hilo y no la devuelve tras una operación grande: con dos basta.
export MALLOC_ARENA_MAX="${MALLOC_ARENA_MAX:-2}"
echo "$MOTOR ${N:-?} $codigo" >"$MARCA_MOTOR"
if [ "$MOTOR" = jighubd ]; then
  # Sigue vivo a los 60 s: el arranque fue bueno (el mismo pid, por el exec).
  (sleep 60; kill -0 "$$" 2>/dev/null && rm -f "$ARRANQUES") >/dev/null 2>&1 &
  exec jighubd --home "$HOME_DIR" --net-config "$CONF"
fi
exec jigd --home "$HOME_DIR" --work "$WORK_DIR" --net-config "$CONF"
