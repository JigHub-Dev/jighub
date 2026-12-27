#!/bin/bash
# Restaura un respaldo hecho por backup.sh. Pensado para correr con jighub y jigd PARADOS (lo hace deploy/restaurar.sh del anfitrión).
#   restore.sh [--preguntar | --confirmado | --lista] <carpeta-del-respaldo | latest> [--solo db|jigd|datos|s3|descargas ...]
#              [--salvar <identificador> ... --por <tu usuario de jighub>]
#   restore.sh --probar <carpeta-del-respaldo | latest>   comprueba que se puede restaurar, sin tocar lo que hay
# Antes de tocar nada dice qué se pierde y desde qué hora (la del nombre del respaldo) y pide escribir «perder desde
# AAAA-MM-DD HH:MM» por la entrada estándar; sin respuesta, se cancela.
# --preguntar: verifica, pide la frase y sale sin tocar nada (deploy/restaurar.sh, antes de parar jighub).
# --confirmado: no pregunta; solo para guiones que ya lo resolvieron. Las dos van DELANTE del respaldo: un restore.sh anterior
# a ellas las toma por un respaldo que no existe y no hace nada.
# Qué hace: verifica MANIFEST.sha256; recrea la base y la restaura (pg_restore); mueve el hogar de jigd a un lado y lo restaura con
# `jig restore` (que verifica cada blob); repone los datos de jighub; devuelve los archivos S3 y, si esta máquina aún no publicó
# ninguno, el instalador de jig. «latest» es el respaldo más nuevo que tenga usuarios (salta los de una instalación vacía).
# Los proyectos borrados del todo que el respaldo trae de vuelta se enseñan antes; jighub los deja cerrados al arrancar y los
# borra cuando quien administra lo confirma. --salvar: ese queda abierto; queda apuntado quién (--por). --lista: solo enseña.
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
case "${1:-}" in --preguntar | --confirmado | --probar | --lista) modo="${1#--}"; shift ;; esac
src="${1:?uso: restore.sh [--preguntar|--confirmado|--lista] <carpeta|latest> [--solo ...] [--salvar <identificador> --por <usuario>]}"; shift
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
[ -d "$src" ] || { echo "no existe el respaldo: $src (los que hay: backup.sh list)" >&2; exit 1; }
only=" db jigd datos s3 descargas "
salvar=""; por=""
while [ $# -gt 0 ]; do
  case "$1" in
    --solo) only=" "; shift
      while [ $# -gt 0 ] && [[ "$1" != --* ]]; do only+="$1 "; shift; done ;;
    --salvar) salvar+=" ${2:?--salvar <identificador>}"; shift 2 ;;
    --por) por="${2:?--por <tu usuario de jighub>}"; shift 2 ;;
    *) echo "opción desconocida: $1. No toco nada" >&2; exit 1 ;;
  esac
done
want() { case "$only" in *" $1 "*) return 0 ;; *) return 1 ;; esac; }
stamp=$(date -u +%Y%m%dT%H%M%SZ)

if [ "$modo" != lista ]; then
  log "verificando $(basename "$src")"
  (cd "$src" && sha256sum --quiet -c MANIFEST.sha256) || { echo "el respaldo no pasa su verificación: no toco nada" >&2; exit 1; }
  while IFS= read -r l; do log "OJO, proyectos que jig no pudo copiar aquel día, $l"; done < <(grep -s -e '^de la copia anterior: ' -e '^sin copia: ' "$src/INFO.txt")
fi

# sin_sitio <carpeta> <qué hacer>: 0 si en ella no cabe otra copia del almacén de jigd, y lo dice.
sin_sitio() {
  local hace libre
  [ -d "$1" ] && [ -d "$src/jigd" ] || return 1
  hace=$(du -sk "$src/jigd" 2>/dev/null | awk '{ print $1 }') || return 1
  libre=$(df -Pk "$1" 2>/dev/null | awk 'NR == 2 { print $4 }') || return 1
  [[ "$hace" =~ ^[0-9]+$ && "$libre" =~ ^[0-9]+$ ]] && [ "$libre" -lt "$hace" ] || return 1
  echo "no hay sitio en $1 para jigd: hacen falta $((hace / 1024 + 1)) MB y quedan $((libre / 1024)) MB. $2. No toco nada" >&2
}

# Se restaura todo aparte y se tira: la base en una temporal del mismo PostgreSQL y el hogar de jigd en una carpeta temporal.
# Hace falta sitio para otra copia de ambos. No mira S3.
if [ "$modo" = probar ]; then
  prueba="${PGDATABASE:-jighub}_prueba_$$"
  tmp=$(mktemp -d)
  limpiar() {
    psql -d postgres -c "drop database if exists \"$prueba\" with (force)" >/dev/null 2>&1 || log "OJO: borra a mano la base «${prueba}»"
    rm -rf "$tmp"
  }
  trap limpiar EXIT
  if sin_sitio "$tmp" "Libera sitio en el disco y repite la prueba"; then exit 3; fi
  mal=0
  if [ -e "$src/jighub.pgdump" ]; then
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
    if jig restore "$src/jigd" "$tmp/home" >&2; then log "SI  jigd: se restaura"; else log "NO  jigd: no se restaura"; mal=1; fi
  fi
  [ "$mal" != 0 ] || log "el respaldo $(basename "$src") se puede restaurar"
  exit "$mal"
fi

# Lo purgado no vuelve al restaurar un respaldo anterior: «purgados» (una línea por cosa purgada, solo identificadores) es la
# unión de la lista de ahora, la que guarda el respaldo diario y la del respaldo que se restaura. jighub la aplica al arrancar.
# Sin seguir enlaces: esto corre como root sobre carpetas de jighub. «awk 1» evita que una última línea sin salto se pegue a la
# siguiente.
lista() { [ ! -f "$1" ] || [ -L "$1" ] || awk 1 "$1"; }
purgado=$({
  lista "$JIGHUB_DATA/purgados"
  lista "$BACKUP_DIR/purgados"
  [ ! -f "$src/jighub-data.tar.gz" ] || tar -xzOf "$src/jighub-data.tar.gz" ./purgados 2>/dev/null | awk 1 || true
} | sed '/^$/d' | LC_ALL=C sort -u)

# Por proyecto borrado del todo: «identificador fecha-del-último-borrado salvado(0|1)». Las fechas, en cifras.
borrados=$(printf '%s\n' "$purgado" |
  { grep -oE '[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z proyecto(-salvado)? [0-9a-z:-]+;' || true; } |
  awk '{ split($3, c, /[:;]/); at = $1; gsub(/[^0-9]/, "", at)
      if ($2 == "proyecto") { if (at > del[c[1]]) del[c[1]] = at } else if (c[2] "" > kept[c[1]]) kept[c[1]] = c[2] "" }
    END { for (p in del) print p, del[p], (del[p] > kept[p] ? 0 : 1) }' | LC_ALL=C sort)

# «identificador organización/proyecto» de lo que trae el volcado, sin base: pg_restore escribe las filas como texto. Los
# nombres solo se enseñan aquí; la lista no los lleva.
nombres_del_respaldo() { # volcado
  pg_restore --data-only --table=organizations --table=projects --file=- "$1" | awk -F'\t' '
    /^COPY / { t = $0; sub(/^COPY /, "", t); sub(/ .*/, "", t); sub(/^.*\./, "", t)
      cols = $0; sub(/^[^(]*\(/, "", cols); sub(/\).*$/, "", cols); n = split(cols, c, ", "); split("", col)
      for (i = 1; i <= n; i++) col[c[i]] = i; next }
    /^\\\.$/ { t = ""; next }
    t == "organizations" { org[$(col["id"])] = $(col["slug"]) }
    t == "projects" { m++; id[m] = $(col["id"]); of[m] = $(col["org_id"]); slug[m] = $(col["slug"]) }
    END { for (i = 1; i <= m; i++) print id[i], org[of[i]] "/" slug[i] }'
}

avisar_borrados() {
  [ -n "$borrados" ] || return 0
  local volcado="" nombres="" leidos=0 id at salvado nombre dia vuelven="" f
  for f in "$src/jighub.pgdump" "$src/base.dump"; do [ ! -e "$f" ] || volcado="$f"; done
  if [ -n "$volcado" ] && nombres=$(nombres_del_respaldo "$volcado") && [ -n "$nombres" ]; then leidos=1; fi
  while read -r id at salvado; do
    nombre="(sin nombre)"
    if [ "$leidos" = 1 ]; then
      nombre=$(printf '%s\n' "$nombres" | awk -v id="$id" '$1 == id { print $2 }')
      [ -n "$nombre" ] || continue # el respaldo no lo trae: no vuelve
    fi
    dia="${at:0:4}-${at:4:2}-${at:6:2}"
    if [ "$salvado" = 1 ]; then
      nombre+="  YA SALVADO: queda abierto"
    elif [[ " $salvar " == *" $id "* ]]; then
      nombre+="  SALVADO ahora por $por: queda abierto"
    fi
    vuelven+=$'\n'"  $id  $nombre  (borrado el $dia)"
  done <<<"$borrados"
  if [ -z "$vuelven" ]; then
    printf 'Este respaldo no trae de vuelta ningún proyecto borrado del todo.\n' >&2
    return 0
  fi
  [ "$leidos" = 1 ] || printf 'No pude leer los nombres del respaldo: estos son TODOS los proyectos borrados de la lista.\n' >&2
  printf 'Proyectos borrados del todo después: quedarán CERRADOS hasta que la administración confirme borrarlos.%s\n' "$vuelven" >&2
  printf 'Se decide en Administración → Borrados restaurados. Para salvar uno ya, cancela y repite añadiendo:\n' >&2
  printf '  --salvar <identificador> --por <tu usuario de jighub>\n' >&2
}

# Salvar: una línea más en la lista, con quién lo pidió. Se comprueba antes de tocar nada.
salvados=""
if [ -n "$salvar" ]; then
  [[ "$por" =~ ^[a-z0-9][a-z0-9-]{1,38}$ ]] ||
    { echo "--salvar necesita --por <tu usuario de jighub>: queda apuntado quién lo pidió. No toco nada" >&2; exit 1; }
  [ -d "$JIGHUB_DATA" ] || { echo "no está $JIGHUB_DATA: no podría apuntar lo salvado. No toco nada" >&2; exit 1; }
  for id in $salvar; do
    linea=$(printf '%s\n' "$borrados" | awk -v id="$id" '$1 == id')
    [ -n "$linea" ] || { echo "no hay ningún proyecto borrado con el identificador $id: no toco nada" >&2; exit 1; }
    read -r _ at salvado <<<"$linea"
    [ "$salvado" = 1 ] || salvados+=$'\n'"$(date -u +%FT%TZ) proyecto-salvado $id:$at:$por;"
  done
fi
if [ "$modo" != probar ]; then avisar_borrados; fi
[ "$modo" != lista ] || exit 0

# El hogar de jigd de ahora se aparta, no se borra: tiene que caber otro. Se mira antes de preguntar y de parar nada.
if want jigd && sin_sitio "$(dirname "$JIG_HOME")" "Libera sitio (por ejemplo, $(basename "$JIG_HOME").previo-* de restauraciones anteriores que ya no quieras)"; then
  exit 1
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

trap '[ $? = 0 ] || log "se cortó a medias: corrige la causa y repite la misma orden ANTES de arrancar jighub y jigd"' EXIT

if want db && [ -e "$src/jighub.pgdump" ]; then
  db="${PGDATABASE:-jighub}"
  log "PostgreSQL: se recrea la base «${db}» y se restaura (pg_restore --clean no sirve con tablas particionadas)"
  # En modo cloud las tablas son del rol sin privilegios de la aplicación:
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
  if grep -q -- --revoked-from <<<"$(jig help operacion 2>/dev/null || true)" && [ -f "$previo/projects/.runners/denied" ] && [ ! -L "$previo/projects" ] && [ ! -L "$previo/projects/.runners" ] &&
    [ ! -L "$previo/projects/.runners/denied" ]; then
    log "jigd: se conservan las revocaciones de runners de $(basename "$previo")"
    revocados=(--revoked-from "$previo")
  fi
  log "jigd: jig restore (verifica antes de escribir)"
  # Sin --no-folders: con él, jig (hasta la 302) no restaura un proyecto con un segundo tronco. Las fichas de carpetas apuntan
  # a rutas absolutas del hogar, que en cada despliegue es el mismo al respaldar y al restaurar.
  jig restore "$src/jigd" "$JIG_HOME" ${revocados[@]+"${revocados[@]}"} >&2
  chown "$JIG_OWNER" "$(dirname "$JIG_HOME")"   # raíz del volumen (nuevo en un servidor nuevo: nace como root)
  chown -R "$JIG_OWNER" "$JIG_HOME"   # el usuario de jigd
fi

if want datos && [ -f "$src/jighub-data.tar.gz" ]; then
  log "datos de jighub: se reponen (sin pisar la caché de árboles)"
  tar -C "$JIGHUB_DATA" -xzf "$src/jighub-data.tar.gz"
  # Versiones publicadas y paquetes van fuera del tar (backup.sh); se copian, sin enlazar lo de ahora al respaldo.
  [ ! -d "$src/jighub-archivos" ] || cp -Rp "$src/jighub-archivos/." "$JIGHUB_DATA/"
  chown -R "$JIGHUB_OWNER" "$JIGHUB_DATA"   # el usuario de jighub
fi

# La lista se repone con cualquier --solo: una base restaurada sin los datos, o en otra máquina, también la necesita.
purgado+="$salvados"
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
if want descargas && [ -d "$src/descargas" ] && [ -n "${JIGHUB_DESCARGAS:-}" ] && [ ! -e "$JIGHUB_DESCARGAS/install.sh" ]; then
  log "instalador de jig publicado: se repone"
  mkdir -p "$JIGHUB_DESCARGAS"
  cp -R "$src/descargas/." "$JIGHUB_DESCARGAS/" # sin -p: el dueño no puede salir de un adjunto igual
  chmod -R u=rwX,go=rX "$JIGHUB_DESCARGAS" # es público: lo sirve otro usuario
fi
log "listo"
