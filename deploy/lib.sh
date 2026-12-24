# shellcheck shell=bash
# Funciones comunes de los scripts de deploy/. No se ejecuta solo.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# En este Mac no hay Docker Desktop: `docker.lima` es el docker de la VM Lima. DOCKER_CLI lo puede fijar quien llama.
# (No se llama DOCKER a propósito: el envoltorio docker.lima lee esa variable y se llamaría a sí mismo sin fin.)
# Con JIGHUB_SIN_DOCKER=1 (construir.sh en una máquina sin Docker) no se pide.
if [ -z "${DOCKER_CLI:-}" ] && [ "${JIGHUB_SIN_DOCKER:-}" != 1 ]; then
  if command -v docker >/dev/null 2>&1; then DOCKER_CLI=docker; elif command -v docker.lima >/dev/null 2>&1; then DOCKER_CLI=docker.lima; else
    echo "No encuentro docker. Instala Docker Engine/Desktop (o Lima: limactl create --name=docker template:docker)." >&2; exit 1
  fi
fi
export DOCKER_CLI="${DOCKER_CLI:-docker}"
# Con Lima y sin `docker` en el anfitrión, docker.lima ejecuta docker DENTRO de la VM y no le llega ninguna variable del entorno
# (COMPOSE_PROJECT_NAME, JIGHUB_IMAGE...), así que compose actuaría sobre otra cosa: se entra con limactl pasando las variables
# de la instalación y solo esas. La VM monta $HOME de solo lectura en la misma ruta: el árbol y JIG_SRC deben estar dentro.
LIMA_VARS='COMPOSE_*,JIGHUB_*,JIGD_*,POSTGRES_*,S3_*,BACKUP_*,OFFSITE_*,ALERTMANAGER_*,PROMETHEUS_*,GRAFANA_*,BUILDX_*,BUILDKIT_*,CARGO_BUILD_JOBS,GO_BUILD_JOBS'
lima_directo() { [ "$(basename "$DOCKER_CLI")" = docker.lima ] && ! command -v docker >/dev/null 2>&1; }
docker_cmd() {
  if lima_directo; then
    LIMA_SHELLENV_BLOCK='*' LIMA_SHELLENV_ALLOW="$LIMA_VARS" limactl shell --preserve-env "${LIMA_INSTANCE:-docker}" docker "$@"
  else
    env -u DOCKER "$DOCKER_CLI" "$@"
  fi
}
dc() { docker_cmd compose "$@"; }

# `up --wait` falla con los contenedores de un solo uso (s3-init sale con 0), así que se espera a /listo del puerto publicado.
esperar_listo() {
  local host port tries=0 max="${1:-180}"
  # Se pregunta donde escucha el puerto: publicado en una IP concreta (JIGHUB_BIND), 127.0.0.1 no contesta.
  host="$(env_get JIGHUB_BIND 127.0.0.1)"
  case "$host" in 0.0.0.0) host=127.0.0.1 ;; ::|'[::]') host='[::1]' ;; \[*) ;; *:*) host="[$host]" ;; esac
  port="$(env_get JIGHUB_PORT 8080)"
  until curl -fsS --noproxy '*' -m 3 "http://${host}:${port}/listo" >/dev/null 2>&1; do
    tries=$((tries + 3))
    if [ "$tries" -ge "$max" ]; then echo "jighub no quedó listo en ${max}s: mira «docker compose logs jighub jigd»" >&2; return 1; fi
    sleep 3
  done
}

env_get() { # env_get CLAVE [defecto] — como compose: gana el entorno y después .env; no lo muestra en pantalla
  local v="${!1-}"
  [ -n "$v" ] || v=$(sed -n "s/^$1=//p" "$ROOT/.env" 2>/dev/null | tail -1)
  printf '%s' "${v:-${2:-}}"
}

# Con una IP como dirección no hay passkeys (WebAuthn pide un nombre): sin GitHub o SSO nadie podría entrar y jighub
# no arranca. Se dice antes de construir, instalar o actualizar nada.
exigir_forma_de_entrar() {
  local base p n sirven=GITHUB
  base="$(env_get JIGHUB_BASE_URL http://localhost:8080)"
  [[ "$base" =~ ^https?://([0-9]{1,3}(\.[0-9]{1,3}){3}|\[[0-9a-fA-F:.]+\])(:[0-9]+)?/?$ ]] || return 0
  # Como dirección de retorno, Google solo admite la IP de la propia máquina.
  [[ ! "$base" =~ ^https?://(127\.|\[::1\]) ]] || sirven='GITHUB GOOGLE'
  for p in $sirven; do
    [ -z "$(env_get "JIGHUB_${p}_CLIENT_ID")" ] || [ -z "$(env_get "JIGHUB_${p}_CLIENT_SECRET")" ] || return 0
  done
  # Un SSO ya puesto en la base también vale; sin base en marcha no hay ninguno que contar.
  n="$(dc exec -T db psql -U jighub -d jighub -Atc "select count(*) from sso_connections where state = 'active'" 2>/dev/null || true)"
  [[ "$n" =~ ^[1-9][0-9]*$ ]] && return 0
  echo "La dirección es una IP ($base) y no hay proveedor para entrar: sin passkeys nadie podría y jighub no arranca. No se cambió nada." >&2
  echo "Dos salidas, en .env: un nombre en JIGHUB_BASE_URL (https://equipo.local o un dominio interno) o un proveedor, JIGHUB_GITHUB_CLIENT_ID y JIGHUB_GITHUB_CLIENT_SECRET (Google no admite direcciones IP)." >&2
  return 1
}

# Imágenes de jighub, jigd y los respaldos. Las locales (`localhost/…`) se construyen aquí: ningún registro público sirve ese
# nombre, así que `docker compose pull` no puede traer otra cosa (`jighub/…` sería Docker Hub, donde ese espacio no es nuestro).
# Las demás son publicadas: se bajan y nunca se construye encima.
imagen() { # imagen jighub|jigd|backup
  case "$1" in
    jighub) env_get JIGHUB_IMAGE localhost/jighub/jighub:dev ;;
    jigd) env_get JIGD_IMAGE localhost/jighub/jigd:dev ;;
    backup) env_get BACKUP_IMAGE localhost/jighub/backup:dev ;;
  esac
}

# preparar_imagenes [siempre]: baja las publicadas que falten (con «siempre», al actualizar, también las que ya están) y construye
# las locales de jighub y los respaldos. La de jigd local no sale de compose: deploy/construir-jigd.sh.
preparar_imagenes() {
  local s img construir=()
  for s in jighub jigd backup; do
    img="$(imagen "$s")"
    case "$img" in
      localhost/*) [ "$s" = jigd ] || construir+=("$s") ;;
      jighub/*) echo "$img se buscaría en Docker Hub, donde ese nombre no es nuestro: en .env las imágenes locales son localhost/$img" >&2; exit 1 ;;
      *) if [ "${1:-}" = siempre ] || ! docker_cmd image inspect "$img" >/dev/null 2>&1; then docker_cmd pull "$img"; fi ;;
    esac
  done
  [ ${#construir[@]} -eq 0 ] || dc build "${construir[@]}"
}

# El arranque de jigd (deploy/jigd/entrypoint.sh) va dentro de su imagen, y una versión nueva de jighub puede traer otro sin que
# haya un jig nuevo que compilar. Si la imagen es local y el suyo es distinto, se pone encima de la que hay.
poner_arranque_de_jigd() {
  local img dentro
  img="$(imagen jigd)"
  [[ "$img" == localhost/* ]] && docker_cmd image inspect "$img" >/dev/null 2>&1 || return 0
  dentro="$(docker_cmd run --rm --entrypoint cat "$img" /usr/local/bin/jigd-entrypoint)"
  [ "$dentro" != "$(cat "$ROOT/deploy/jigd/entrypoint.sh")" ] || return 0
  echo "   jigd: su arranque cambió; lo pongo sobre la imagen que hay (sin recompilar jig)"
  printf 'FROM %s\nUSER root\nCOPY entrypoint.sh /usr/local/bin/jigd-entrypoint\nRUN chmod 0755 /usr/local/bin/jigd-entrypoint\nUSER jig\n' "$img" |
    docker_cmd build -q -t "$img" -f - "$ROOT/deploy/jigd"
}

# Con el almacén de imágenes de containerd (el de Docker 29), mover una etiqueta borra la imagen que la tenía aunque un contenedor
# corra con ella, y actualizar.sh ya no podría guardarla para volver: antes de construir jigd encima, se le pone otro nombre.
guardar_jigd_anterior() { # guardar_jigd_anterior <etiqueta que se va a construir>
  [[ "$1" == localhost/*:* ]] && docker_cmd image inspect "$1" >/dev/null 2>&1 || return 0
  docker_cmd tag "$1" "${1%:*}:anterior"
}

# Nombre del proyecto de compose: el docker-compose.yml ya no lo fija. Gana, en este orden, el entorno, el .env y «jighub» (así una
# instalación que ya usaba los volúmenes jighub_* sigue usándolos). Dos instalaciones en una máquina: otro COMPOSE_PROJECT_NAME en cada .env.
COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-$(env_get COMPOSE_PROJECT_NAME jighub)}"
export COMPOSE_PROJECT_NAME
