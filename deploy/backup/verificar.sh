#!/bin/bash
# Verifica que el último respaldo de backup.sh se puede restaurar Y que trae lo que hace falta:
#   sumas (MANIFEST.sha256), la base restaurada en una temporal (jighub_verif_<fecha>_<pid>), filas en las tablas principales,
#   los archivos que la base nombra (adjuntos de versiones y paquetes), los datos de jighub y el almacén de jigd.
# Nunca restaura sobre la base en uso: el nombre de la temporal lo compone este guion, no hay variable ni argumento que lo
# cambie, y solo borra la base que él mismo creó.
#   verificar.sh        sin argumentos. Con BACKUP_VERIFICAR=1, backup.sh lo corre tras cada respaldo (apagado por omisión).
# Sale con 0 (SI), 1 (NO) o 3 (no se pudo verificar: sin respaldo, sin sitio o sin permiso para crear la base).
# Deja en BACKUP_STATUS_DIR:
#   verificacion        «<segundos desde 1970> SI|NO <motivo>»
#   restauracion_ok     con SI
#   restauracion_fallo  con NO: la marca que ya avisan /admin/respaldos, las alertas y el vigilante
# Variables: las libpq (PGHOST, PGUSER, PGDATABASE, PGPASSWORD), BACKUP_DIR, BACKUP_STATUS_DIR y BACKUP_MIN_FREE_PCT, como
# backup.sh.
set -euo pipefail

BACKUP_DIR="${BACKUP_DIR:-/backups}"
BACKUP_STATUS_DIR="${BACKUP_STATUS_DIR:-/status}"
LIBRE_PCT="${BACKUP_MIN_FREE_PCT:-15}"
log() { printf '%s verificar: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

[ $# = 0 ] || { echo "uso: verificar.sh (sin argumentos: verifica el último respaldo)" >&2; exit 2; }

prueba="jighub_verif_$(date -u +%Y%m%d%H%M%S)_$$"
creada=0
listado=""
limpiar() {
  if [ "$creada" = 1 ]; then
    psql -d postgres -X -c "drop database if exists \"$prueba\" with (force)" >/dev/null 2>&1 || log "OJO: borra a mano la base «${prueba}»"
  fi
  [ -z "$listado" ] || rm -f "$listado"
}
trap limpiar EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mark() { # nombre texto: entero y renombrado, legible por jighub
  [ -d "$BACKUP_STATUS_DIR" ] || return 0
  printf '%s\n' "$2" >"$BACKUP_STATUS_DIR/.$1.tmp" && chmod 0644 "$BACKUP_STATUS_DIR/.$1.tmp" &&
    mv -f "$BACKUP_STATUS_DIR/.$1.tmp" "$BACKUP_STATUS_DIR/$1" || log "AVISO: no pude escribir $BACKUP_STATUS_DIR/$1"
}
bien() { # motivo
  log "SI  $1"
  mark verificacion "$(date -u +%s) SI $1"
  rm -f "$BACKUP_STATUS_DIR/restauracion_fallo"
  mark restauracion_ok "$(date -u +%s)"
  exit 0
}
mal() { # motivo
  log "NO  $1"
  mark verificacion "$(date -u +%s) NO $1"
  # backup.sh reconoce este comienzo: su restauración de prueba, que no mira los archivos, no quita este fallo.
  mark restauracion_fallo "la verificación del respaldo falló: $1"
  exit 1
}
sin_verificar() { # motivo: no dice nada del respaldo, así que no toca las marcas de restauración
  log "NO  sin verificar: $1"
  mark verificacion "$(date -u +%s) NO sin verificar: $1"
  exit 3
}

src=""
for d in "$BACKUP_DIR"/jighub-*; do # el glob sale en orden: queda el más nuevo
  if [[ -d "$d" && "$d" != *.partial ]]; then src="$d"; fi
done
[ -n "$src" ] || sin_verificar "no hay ningún respaldo en $BACKUP_DIR"
nombre=$(basename "$src")
log "verificando $nombre"

(cd "$src" && sha256sum --quiet -c MANIFEST.sha256) >&2 || mal "$nombre: las sumas de MANIFEST.sha256 no coinciden"
[ -f "$src/jighub.pgdump" ] || mal "$nombre: no trae jighub.pgdump"

[[ "$prueba" =~ ^jighub_verif_[0-9]+_[0-9]+$ && "$prueba" != "${PGDATABASE:-jighub}" ]] ||
  sin_verificar "el nombre de la base temporal no es seguro"

# Sitio: la base otra vez y su WAL (con contenedores, en el mismo disco que las copias).
ocupa=$(psql -X -Atc 'select pg_database_size(current_database()) / 1024' 2>/dev/null) || ocupa=0
case "$ocupa" in '' | *[!0-9]*) ocupa=0 ;; esac
read -r total libre < <(df -Pk "$BACKUP_DIR" | awk 'NR == 2 { print $2, $4 }')
[ $((libre - ocupa * 2)) -ge $((total * LIBRE_PCT / 100)) ] || sin_verificar "no hay sitio para otra copia de la base"

psql -d postgres -X -v ON_ERROR_STOP=1 -c "create database \"$prueba\"" >/dev/null ||
  sin_verificar "no pude crear la base temporal (¿el usuario de PostgreSQL tiene CREATEDB?)"
creada=1
# «jighub.rls=off»: con el aislamiento por organización encendido, un usuario sin privilegios contaría cero filas.
consulta() { PGOPTIONS="${PGOPTIONS:-} -c jighub.rls=off" psql -d "$prueba" -X -v ON_ERROR_STOP=1 -At "$@"; }
[ "$(consulta -c 'select current_database()')" = "$prueba" ] || sin_verificar "la conexión no llega a la base temporal"

# Sin --create ni --clean: pg_restore solo escribe en la base que se le nombra.
pg_restore --no-owner --exit-on-error --dbname="$prueba" "$src/jighub.pgdump" >&2 || mal "$nombre: la base no se restaura"

cuentas=$(consulta -c 'select (select count(*) from users), (select count(*) from organizations), (select count(*) from projects), (select count(*) from goose_db_version)') ||
  mal "$nombre: en la base restaurada faltan tablas principales"
IFS='|' read -r usuarios orgs proyectos migraciones <<<"$cuentas"
for n in "$usuarios" "$orgs" "$proyectos" "$migraciones"; do
  case "$n" in '' | *[!0-9]*) mal "$nombre: no pude contar las filas de las tablas principales" ;; esac
done
[ "$migraciones" -gt 0 ] || mal "$nombre: la tabla goose_db_version está vacía"
if [ "$usuarios" = 0 ]; then
  # Una instalación recién hecha no tiene a nadie; si un respaldo anterior sí, se perdió algo.
  if grep -qs '^usuarios: [1-9]' "$BACKUP_DIR"/jighub-*/INFO.txt; then
    mal "$nombre: la tabla users está vacía y un respaldo anterior tenía cuentas"
  fi
else
  [ "$orgs" -gt 0 ] || mal "$nombre: la tabla organizations está vacía"
fi
if [ "$proyectos" = 0 ]; then # sin proyectos todavía es normal; con proyectos en jigd, no
  for d in "$src"/jigd/*/projects/*/; do
    [ ! -d "$d" ] || mal "$nombre: la tabla projects está vacía y el almacén de jigd tiene proyectos"
  done
fi

# Los mismos archivos que mira la comprobación de integridad de jighub. Las descargas de código de una versión se vuelven a
# preparar solas: que falten se dice, pero no es un NO.
listado=$(mktemp)
consulta -c "select 'adjunto', size, storage_key from release_attachments union all select 'paquete', size, storage_key from package_files union all select 'descarga', size, storage_key from release_assets where state = 'ready'" >"$listado" ||
  mal "$nombre: no pude leer qué archivos nombra la base"
archivos=0 faltan=0 descargas=0 primero=""
while IFS='|' read -r tipo tam clave; do
  [ -n "$clave" ] || continue
  archivos=$((archivos + 1))
  f="$src/jighub-archivos/$clave"
  if [ -f "$f" ] && [ "$(wc -c <"$f")" -eq "$tam" ]; then continue; fi
  if [ "$tipo" = descarga ]; then
    descargas=$((descargas + 1))
  else
    faltan=$((faltan + 1))
    [ -n "$primero" ] || primero="$clave"
  fi
done <"$listado"
[ "$faltan" = 0 ] || mal "$nombre: faltan o no miden lo anotado $faltan de $archivos archivos referenciados (el primero, $primero)"

if [ -f "$src/jighub-data.tar.gz" ]; then
  tar -tzf "$src/jighub-data.tar.gz" >/dev/null || mal "$nombre: jighub-data.tar.gz no se lee"
fi
for d in "$src"/jigd/*/; do
  [ -d "$d" ] || continue
  command -v jig >/dev/null || sin_verificar "falta la orden jig para comprobar el almacén de jigd"
  JIG_NO_AUTOSTART=1 jig restore --check "${d%/}" >&2 || mal "$nombre: el almacén de jigd no pasa «jig restore --check»"
done

aparte=""
[ "$descargas" = 0 ] || aparte="; $descargas descargas de código habrá que prepararlas de nuevo"
bien "$nombre: se restaura ($usuarios cuentas, $proyectos proyectos, $archivos archivos referenciados)$aparte"
