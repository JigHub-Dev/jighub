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
    if [ "$tries" -ge "$max" ]; then
      echo "jighub no quedó listo en ${max}s: «curl http://${host}:${port}/listo» dice qué falta; mira «docker compose ps» y «docker compose logs db jighub jigd»" >&2
      return 1
    fi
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
  echo "La dirección es una IP ($base) y no hay proveedor para entrar: sin passkeys nadie podría y jighub no arranca. No se construyó ni se arrancó nada." >&2
  echo "Dos salidas, en .env: un nombre en JIGHUB_BASE_URL (https://equipo.local o un dominio interno) o un proveedor, JIGHUB_GITHUB_CLIENT_ID y JIGHUB_GITHUB_CLIENT_SECRET (Google no admite direcciones IP)." >&2
  return 1
}

# Comprobaciones de antes de tocar nada: dicen qué pasa y qué hacer.

exigir_docker() {
  local version
  docker_cmd version --format '{{.Server.Version}}' >/dev/null 2>&1 || {
    docker_cmd version >/dev/null || true # que se vea su error
    echo "Docker no contesta. Arráncalo (sudo systemctl start docker, Docker Desktop o limactl start docker); si dice «permission denied», mete tu usuario en el grupo docker y vuelve a entrar. No se cambió nada." >&2
    return 1
  }
  version="$(dc version --short 2>/dev/null)" || {
    echo "Falta Docker Compose v2 («docker compose», sin guion): instala docker-compose-plugin. No se cambió nada." >&2
    return 1
  }
  case "${version#v}" in
    1.* | 2.0.* | 2.1.0) echo "Docker Compose $version es viejo: hace falta 2.1.1 o posterior. Actualiza docker-compose-plugin. No se cambió nada." >&2; return 1 ;;
  esac
}

exigir_curl() {
  command -v curl >/dev/null 2>&1 || { echo "Falta curl, con el que se comprueba que jighub arrancó: instálalo y repite. No se cambió nada." >&2; return 1; }
}

# Para construir: Docker Engine 23 o posterior (17 a 22 son versiones viejas de Docker) y buildx.
exigir_para_construir() {
  local version
  version="$(docker_cmd version --format '{{.Server.Version}}' 2>/dev/null)" || version=""
  case "${version%%.*}" in
    17 | 18 | 19 | 20 | 21 | 22) echo "Docker Engine $version es viejo: hace falta el 23 o posterior. Actualízalo. No se cambió nada." >&2; return 1 ;;
  esac
  docker_cmd buildx version >/dev/null 2>&1 ||
    { echo "Falta buildx, con el que se construyen las imágenes: instala docker-buildx-plugin. No se cambió nada." >&2; return 1; }
}

# exigir_sitio <GB>: donde Docker guarda sus cosas. Si está dentro de una máquina virtual no se ve desde aquí y no se mira.
exigir_sitio() {
  local gb="${JIGHUB_MIN_LIBRE_GB:-$1}" dir libre
  dir="$(docker_cmd info --format '{{.DockerRootDir}}' 2>/dev/null)" || return 0
  [ -n "$dir" ] && [ -d "$dir" ] || return 0
  libre="$(df -Pk "$dir" 2>/dev/null | awk 'NR == 2 { print $4 }')" || return 0
  [[ "$libre" =~ ^[0-9]+$ && "$gb" =~ ^[0-9]+$ ]] || return 0
  [ "$libre" -ge $((gb * 1024 * 1024)) ] && return 0
  echo "Poco sitio en $dir: quedan $((libre / 1024 / 1024)) GB y hacen falta unos $gb. Libera («docker builder prune», «docker image prune») o amplía el disco. Con JIGHUB_MIN_LIBRE_GB=0 delante no se mira. No se cambió nada." >&2
  return 1
}

# .env con los tres secretos que compose exige. No enseña ningún valor.
exigir_env() {
  local v faltan=""
  for v in POSTGRES_PASSWORD S3_SECRET_KEY JIGHUB_SECRET_KEY; do [ -n "$(env_get "$v")" ] || faltan="$faltan $v"; done
  [ -n "$faltan" ] || return 0
  if [ ! -f "$ROOT/.env" ]; then
    echo "No hay .env en $ROOT. Si jighub ya está instalado, copia aquí el .env (y docker-compose.override.yml) de esa instalación; si no, empieza con deploy/instalar.sh. No se cambió nada." >&2
  else
    echo "Al .env le falta:$faltan. Si jighub ya arrancó alguna vez, repón los valores de tu copia de .env (unos nuevos no abren la base ni las claves); si nunca arrancó, borra .env y corre deploy/instalar.sh. No se cambió nada." >&2
  fi
  return 1
}

# ¿Alguna imagen se construye aquí? ¿Falta una de las que se construyen aquí?
construye_aqui() {
  local s
  for s in jighub jigd backup; do [[ "$(imagen "$s")" != localhost/* ]] || return 0; done
  return 1
}
falta_imagen() { # jighub|jigd|backup
  local img
  img="$(imagen "$1")"
  [[ "$img" == localhost/* ]] && ! docker_cmd image inspect "$img" >/dev/null 2>&1
}

# Para construir jigd hace falta su código: JIG_SRC o un jig en esta máquina (jighubd lo baja con git).
exigir_codigo_de_jig() {
  [ "${JIGHUB_MOTOR:-jigd}" = jigd ] || return 0
  [ -z "${JIG_SRC:-}" ] || return 0
  command -v "${JIG_BIN:-jig}" >/dev/null 2>&1 || [ -x "$HOME/.jig/bin/jig" ] || {
    echo "Para construir jigd hace falta su código: pon delante JIG_SRC=/ruta/completa a una copia de https://github.com/jighub-dev/jig, o en JIGD_IMAGE una imagen ya hecha. No se cambió nada." >&2
    return 1
  }
}

# Los puertos que se publican, libres o ya de esta instalación.
exigir_puertos() {
  local fila servicio var puerto host
  for fila in "jighub JIGHUB 8080" "jigd JIGD 7080" "s3 S3_CONSOLE 9001"; do
    read -r servicio var puerto <<<"$fila"
    puerto="$(env_get "${var}_PORT" "$puerto")"
    host="$(env_get "${var}_BIND" 127.0.0.1)"
    case "$host" in 0.0.0.0) host=127.0.0.1 ;; ::|'[::]') host=::1 ;; \[*\]) host="${host#?}"; host="${host%?}" ;; esac
    (exec 3<>"/dev/tcp/$host/$puerto") 2>/dev/null || continue
    [ -z "$(dc ps -q "$servicio" 2>/dev/null)" ] || continue
    echo "El puerto $puerto (${servicio}) ya está ocupado por otro programa. No se cambió nada." >&2
    if [ -f "$ROOT/.env" ]; then
      echo "Cambia ${var}_PORT en .env (si es el de jighub, también el puerto de JIGHUB_BASE_URL) o para ese programa, y repite." >&2
    elif [ "$servicio" = jighub ]; then
      echo "Repite con otro puerto: deploy/instalar.sh --port 18080 --url http://localhost:18080" >&2
    else
      echo "Repite con otro puerto delante: ${var}_PORT=1$puerto deploy/instalar.sh" >&2
    fi
    return 1
  done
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
  # Lo que dirá `jighub version` si nadie puso JIGHUB_VERSION: la etiqueta de git de esta carpeta (dentro de la imagen no hay git).
  if [ -e .git ]; then
    JIGHUB_VERSION_ARBOL="$(git describe --tags --always --match 'v[0-9]*' 2>/dev/null || true)"
    export JIGHUB_VERSION_ARBOL
  fi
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

# La versión publicada de jig que fija motor/Cargo.lock: «<número de la etiqueta> <confirmación>». De ella salen jighubd y el
# jigd al que se vuelve.
version_de_jig_fijada() { # Cargo.lock
  local fijo
  fijo="$(sed -n 's|^source = "git+https://github.com/jighub-dev/jig?tag=v\{0,1\}\([0-9]*\)#\([0-9a-f]\{40\}\)"$|\1 \2|p' "$1" 2>/dev/null | sort -u)"
  [ "$(printf '%s\n' "$fijo" | grep -c .)" = 1 ] ||
    { echo "motor/Cargo.lock no fija una versión de jig: publícala o da un ref-jig" >&2; return 1; }
  printf '%s\n' "$fijo"
}

# Qué motor hay («jigd 309», «jighubd 309») y, si corre sobre sus datos, el código con el que se confirma volver a jigd.
# shellcheck disable=SC2016 # las variables son las de dentro del contenedor
PREGUNTA_MOTOR='m=jigd; ! command -v jighubd >/dev/null 2>&1 || m=jighubd; n=$("$m" --version 2>/dev/null </dev/null | sed -n "s/.*@\([0-9][0-9]*\).*/\1/p"); c=; [ ! -f /data/motor ] || read -r _ _ c </data/motor; echo "$m ${n:-?} $c"'
motor_de_imagen() { docker_cmd run --rm --network none --entrypoint sh "$1" -c "$PREGUNTA_MOTOR"; }

# actualizar.sh: cambiar de motor pide el mismo @N de jig, y de jighubd a jigd no se vuelve sin JIGD_VOLVER_A_JIGD.
exigir_mismo_motor() { # lo que corre (vacío si nada), lo que trae la imagen nueva
  local antes="" antes_n="" codigo="" llega="" llega_n="" _resto
  read -r antes antes_n codigo <<<"$1"
  read -r llega llega_n _resto <<<"$2"
  [ -n "$antes" ] && [ "$antes" != "$llega" ] || return 0
  if [ "$antes_n" != "$llega_n" ]; then
    echo "corre $antes de jig @$antes_n y la imagen nueva trae $llega de jig @$llega_n: tienen que ser el mismo @N. No se cambió nada" >&2
    return 1
  fi
  [ "$llega" = jigd ] || return 0
  [ -n "$codigo" ] && [ "$(env_get JIGD_VOLVER_A_JIGD)" = "$codigo" ] && return 0
  echo "AVISO: corre jighubd y la imagen nueva trae jigd: actualizar no vuelve a jigd. No se cambió nada." >&2
  echo "Para seguir en jighubd: JIGHUB_MOTOR=jighubd deploy/construir-jigd.sh. Para volver a jigd a propósito: JIGD_VOLVER_A_JIGD=$codigo en .env y JIGD_IMAGE=localhost/jighub/jigd:vuelta." >&2
  return 1
}

# Antes de construir jighubd sobre una imagen con jigd, esa se guarda con un nombre que no se mueve: es a la que se vuelve.
guardar_jigd_de_vuelta() { # etiqueta que se va a construir, motor que va a llevar
  local hay
  [ "$2" = jighubd ] && docker_cmd image inspect "$1" >/dev/null 2>&1 || return 0
  hay=$(motor_de_imagen "$1")
  [ "${hay%% *}" != jigd ] || docker_cmd tag "$1" localhost/jighub/jigd:vuelta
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
