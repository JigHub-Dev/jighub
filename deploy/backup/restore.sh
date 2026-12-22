#!/bin/bash
# Restaura un respaldo hecho por backup.sh. Pensado para correr con jighub y jigd PARADOS (lo hace deploy/restaurar.sh del anfitrión).
#   restore.sh [--preguntar | --confirmado] <carpeta-del-respaldo | latest> [--solo db|jigd|datos|s3|descargas ...]
#   restore.sh --probar <carpeta-del-respaldo | latest>   comprueba que se puede restaurar, sin tocar lo que hay
# Antes de tocar nada dice qué se pierde y desde qué hora (la del nombre del respaldo) y pide escribir «perder desde
# AAAA-MM-DD HH:MM» por la entrada estándar; sin respuesta, se cancela.
# --preguntar: verifica, pide la frase y sale sin tocar nada (deploy/restaurar.sh, antes de parar jighub).
# --confirmado: no pregunta; solo para guiones que ya lo resolvieron. Las dos van DELANTE del respaldo: un restore.sh anterior
# a ellas las toma por un respaldo que no existe y no hace nada.
# Qué hace: verifica MANIFEST.sha256; recrea la base y la restaura (pg_restore); mueve el hogar de jigd a un lado y lo restaura con
# `jig restore` (que verifica cada blob); repone los datos de jighub; devuelve los archivos S3 y, si esta máquina aún no publicó
# ninguno, el instalador de jig. «latest» es el respaldo más nuevo que tenga usuarios (salta los de una instalación vacía).
# OJO, LO DE AHORA SE PIERDE: la base se elimina y se crea de nuevo, y los datos de jighub y los archivos de S3 se pisan. Solo el
# hogar de jigd queda aparte, como <hogar>.previo-<fecha>. Si lo de ahora importa, respalda antes (`jighub-servidor.sh restaurar`
# lo hace solo; con contenedores, deploy/respaldar.sh).
set -euo pipefail
BACKUP_DIR="${BACKUP_DIR:-/backups}"
JIG_HOME="${JIG_HOME:-/jigd/home}"
JIGHUB_DATA="${JIGHUB_DATA:-/jighub-data}"
# Dueños de lo restaurado: en las imágenes, los dos son el uid 10001; sin Docker, los usuarios de cada servicio.
JIG_OWNER="${JIG_OWNER:-10001:10001}"
JIGHUB_OWNER="${JIGHUB_OWNER:-10001:10001}"
log() { printf '%s restaurar: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

modo=restaurar
case "${1:-}" in --preguntar | --confirmado | --probar) modo="${1#--}"; shift ;; esac
src="${1:?uso: restore.sh [--preguntar|--confirmado] <carpeta|latest> [--solo db|jigd|datos|s3|descargas ...]}"; shift
if [ "$src" = latest ]; then
  src=""
  for d in "$BACKUP_DIR"/jighub-*; do # el glob sale en orden: queda el más nuevo
    [[ -d "$d" && "$d" != *.partial ]] || continue
    if grep -qsx 'usuarios: 0' "$d/INFO.txt"; then log "latest: salto $(basename "$d"), de una instalación sin usuarios"; continue; fi
    src="$d"
  done
  [ -n "$src" ] || { echo "no hay ningún respaldo con usuarios en $BACKUP_DIR: nómbralo" >&2; exit 1; }
  log "latest es $(basename "$src")"
fi
[ -d "$src" ] || { echo "no existe el respaldo: $src" >&2; exit 1; }
only=" db jigd datos s3 descargas "
if [ "${1:-}" = "--solo" ]; then only=" ${*:2} "; fi
want() { case "$only" in *" $1 "*) return 0 ;; *) return 1 ;; esac; }
stamp=$(date -u +%Y%m%dT%H%M%SZ)

log "verificando $(basename "$src")"
(cd "$src" && sha256sum --quiet -c MANIFEST.sha256) || { echo "el respaldo no pasa su verificación: no toco nada" >&2; exit 1; }

# Se restaura todo aparte y se tira: la base en una temporal del mismo PostgreSQL y el hogar de jigd en una carpeta temporal.
# Hace falta sitio para otra copia de ambos. No mira S3.
if [ "$modo" = probar ]; then
  prueba="${PGDATABASE:-jighub}_prueba_$$"
  tmp=$(mktemp -d)
  limpiar() {
    psql -d postgres -c "drop database if exists \"$prueba\" with (force)" >/dev/null 2>&1 || log "OJO: borra a mano la base «$prueba»"
    rm -rf "$tmp"
  }
  trap limpiar EXIT
  mal=0
  if [ -f "$src/jighub.pgdump" ]; then
    psql -d postgres -v ON_ERROR_STOP=1 -c "create database \"$prueba\"" >/dev/null
    if pg_restore --no-owner --exit-on-error --dbname="$prueba" "$src/jighub.pgdump" &&
      n=$(psql -d "$prueba" -Atc 'select (select count(*) from users) || '"' cuentas, '"' || (select count(*) from projects) || '"' proyectos'"''); then
      log "SI  base: se restaura ($n)"
    else
      log "NO  base: no se restaura"; mal=1
    fi
  else
    log "NO  base: el respaldo no trae jighub.pgdump"; mal=1
  fi
  if [ -f "$src/jighub-data.tar.gz" ]; then
    if tar -tzf "$src/jighub-data.tar.gz" >/dev/null; then log "SI  datos de jighub: se leen"; else log "NO  datos de jighub: el archivo no se lee"; mal=1; fi
  fi
  if [ -d "$src/jigd" ] && [ -n "$(ls -A "$src/jigd")" ]; then
    if jig restore "$src/jigd" "$tmp/home" --no-folders >&2; then log "SI  jigd: se restaura"; else log "NO  jigd: no se restaura"; mal=1; fi
  fi
  [ "$mal" != 0 ] || log "el respaldo $(basename "$src") se puede restaurar"
  exit "$mal"
fi

if [ "$modo" != confirmado ]; then
  [[ $(basename "$src") =~ ^jighub-([0-9]{4})([0-9]{2})([0-9]{2})T([0-9]{2})([0-9]{2}) ]] ||
    { echo "no sé de cuándo es el respaldo $src (se espera jighub-AAAAMMDDTHHMMSSZ): no toco nada" >&2; exit 1; }
  desde="${BASH_REMATCH[1]}-${BASH_REMATCH[2]}-${BASH_REMATCH[3]} ${BASH_REMATCH[4]}:${BASH_REMATCH[5]}"
  frase="perder desde $desde"
  pierde=""
  ! want db || pierde+=$'\n  - la base: cuentas, issues, comentarios, propuestas y ajustes'
  ! want jigd || pierde+=$'\n  - los proyectos de jigd y su historia (lo de ahora queda aparte, como <hogar>.previo-<fecha>)'
  ! want datos || pierde+=$'\n  - los datos de jighub: adjuntos, versiones publicadas y paquetes'
  ! want s3 || pierde+=$'\n  - los archivos de S3'
  printf 'Restaurar %s BORRA o pisa lo escrito en jighub desde el %s UTC:%s\nPara seguir escribe «%s»: ' "$(basename "$src")" "$desde" "$pierde" "$frase" >&2
  IFS= read -r r || r=""
  [ "$r" = "$frase" ] || { printf '\ncancelado: no se cambió nada\n' >&2; exit 1; }
  [ "$modo" != preguntar ] || exit 0
fi

if want db && [ -f "$src/jighub.pgdump" ]; then
  db="${PGDATABASE:-jighub}"
  log "PostgreSQL: se recrea la base «$db» y se restaura (pg_restore --clean no sirve con tablas particionadas)"
  # En modo cloud las tablas son del rol sin privilegios de la aplicación (docs/DESPLIEGUE.md «Primer arranque en la nube»):
  # con BACKUP_APP_ROLE la base y sus objetos se recrean a su nombre, no al del superusuario que restaura.
  owner="${BACKUP_APP_ROLE:-}"
  psql -d postgres -v ON_ERROR_STOP=1 -c "drop database if exists \"$db\" with (force)" -c "create database \"$db\"${owner:+ owner \"$owner\"}"
  pg_restore --no-owner ${owner:+--role="$owner"} --exit-on-error --dbname="$db" "$src/jighub.pgdump"
fi

if want jigd && [ -d "$src/jigd" ] && [ -n "$(ls -A "$src/jigd")" ]; then
  previo=""
  if [ -e "$JIG_HOME" ]; then
    previo="$JIG_HOME.previo-$stamp"
    log "hogar de jigd actual → $(basename "$previo")"
    mv "$JIG_HOME" "$previo"
  else # una restauración anterior cortada: el hogar ya estaba apartado
    for d in "$JIG_HOME".previo-*; do [ ! -d "$d" ] || previo="$d"; done
  fi
  # Los runners revocados después del respaldo solo están en el hogar apartado, y «jig restore» no lo mira solo. El archivo
  # existe desde jig @230, el que admite --revoked-from; a uno anterior no se le pasa. Sin seguir enlaces: esto corre como root
  # sobre carpetas de jigd.
  revocados=()
  if jig help operacion 2>/dev/null | grep -q -- --revoked-from && [ -f "$previo/projects/.runners/denied" ] && [ ! -L "$previo/projects" ] && [ ! -L "$previo/projects/.runners" ] &&
    [ ! -L "$previo/projects/.runners/denied" ]; then
    log "jigd: se conservan las revocaciones de runners de $(basename "$previo")"
    revocados=(--revoked-from "$previo")
  fi
  log "jigd: jig restore (verifica antes de escribir)"
  # --no-folders: las fichas de carpetas apuntan a rutas absolutas del hogar original.
  jig restore "$src/jigd" "$JIG_HOME" --no-folders ${revocados[@]+"${revocados[@]}"} >&2
  chown "$JIG_OWNER" "$(dirname "$JIG_HOME")"   # raíz del volumen (nuevo en un servidor nuevo: nace como root)
  chown -R "$JIG_OWNER" "$JIG_HOME"   # el usuario de jigd
fi

# Lo purgado no vuelve al restaurar un respaldo anterior: «purgados» (una línea por cosa purgada, solo identificadores) es la
# unión de la lista de ahora, la que guarda el respaldo diario y la del respaldo que se restaura. jighub la aplica al arrancar.
# Se repone con cualquier --solo: una base restaurada sin los datos, o en otra máquina, también la necesita. «awk 1» evita
# que una última línea sin salto se pegue a la siguiente. Sin seguir enlaces: esto corre como root sobre carpetas de jighub.
lista() { [ ! -f "$1" ] || [ -L "$1" ] || awk 1 "$1"; }
purgado=$({
  lista "$JIGHUB_DATA/purgados"
  lista "$BACKUP_DIR/purgados"
  [ ! -f "$src/jighub-data.tar.gz" ] || tar -xzOf "$src/jighub-data.tar.gz" ./purgados 2>/dev/null | awk 1 || true
} | sed '/^$/d' | LC_ALL=C sort -u)

if want datos && [ -f "$src/jighub-data.tar.gz" ]; then
  log "datos de jighub: se reponen (sin pisar la caché de árboles)"
  tar -C "$JIGHUB_DATA" -xzf "$src/jighub-data.tar.gz"
  chown -R "$JIGHUB_OWNER" "$JIGHUB_DATA"   # el usuario de jighub
fi

if [ -n "$purgado" ]; then
  if [ -d "$JIGHUB_DATA" ]; then
    tmp=$(mktemp "$JIGHUB_DATA/.purgados.XXXXXX")
    printf '%s\n' "$purgado" >"$tmp"
    chown "$JIGHUB_OWNER" "$tmp"
    mv -f "$tmp" "$JIGHUB_DATA/purgados"
  else
    log "OJO: no está $JIGHUB_DATA: la lista de lo purgado no se repuso (jighub la pide al abrir)"
  fi
fi

if want s3 && [ -d "$src/s3" ] && [ -n "${RCLONE_CONFIG_S3_TYPE:-}" ]; then
  log "archivos S3: rclone copy → ${S3_BUCKET:-jighub}"
  rclone mkdir --contimeout 10s --retries 2 "s3:${S3_BUCKET:-jighub}"
  rclone copy --quiet --contimeout 10s --retries 2 "$src/s3" "s3:${S3_BUCKET:-jighub}" >&2
fi
# Solo en una máquina sin instalador publicado: nunca pisa una publicación posterior al respaldo.
if want descargas && [ -f "$src/descargas.tar" ] && [ -n "${JIGHUB_DESCARGAS:-}" ] && [ ! -e "$JIGHUB_DESCARGAS/install.sh" ]; then
  log "instalador de jig publicado: se repone"
  mkdir -p "$JIGHUB_DESCARGAS"
  tar -C "$JIGHUB_DESCARGAS" -xpf "$src/descargas.tar"
fi
log "listo"
