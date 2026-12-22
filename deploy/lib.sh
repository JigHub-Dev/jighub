# shellcheck shell=bash
# Funciones comunes de los scripts de deploy/. No se ejecuta solo.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# En este Mac no hay Docker Desktop: `docker.lima` es el docker de la VM Lima. DOCKER_CLI lo puede fijar quien llama.
# (No se llama DOCKER a propósito: el envoltorio docker.lima lee esa variable y se llamaría a sí mismo sin fin.)
if [ -z "${DOCKER_CLI:-}" ]; then
  if command -v docker >/dev/null 2>&1; then DOCKER_CLI=docker; elif command -v docker.lima >/dev/null 2>&1; then DOCKER_CLI=docker.lima; else
    echo "No encuentro docker. Instala Docker Engine/Desktop (o Lima: limactl create --name=docker template:docker)." >&2; exit 1
  fi
fi
export DOCKER_CLI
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

# Nombre del proyecto de compose: el docker-compose.yml ya no lo fija. Gana, en este orden, el entorno, el .env y «jighub» (así una
# instalación que ya usaba los volúmenes jighub_* sigue usándolos). Dos instalaciones en una máquina: otro COMPOSE_PROJECT_NAME en cada .env.
COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-$(env_get COMPOSE_PROJECT_NAME jighub)}"
export COMPOSE_PROJECT_NAME
