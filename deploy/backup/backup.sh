#!/bin/bash
# Respaldos de jighub: PostgreSQL (pg_dump), almacén de jigd (`jig backup`, consistente sin parar jigd), datos de jighub
# (secret.key y claves) y archivos S3 (RustFS local). Cada respaldo es una carpeta autónoma con MANIFEST.sha256.
# Lo que no cambió desde el respaldo anterior (tablas de la base, blobs de jigd, versiones publicadas, paquetes, archivos de
# ejecuciones, S3) se guarda una sola vez: es un enlace duro al mismo archivo. Cada carpeta sigue entera y se restaura, se copia o se borra sola. Un enlace duro no protege de un
# archivo dañado en el disco: lo comparten las copias que lo tienen (la de otra máquina, no). Nada escribe
# encima de un archivo de un respaldo.
#   backup.sh loop       espera a BACKUP_HORA (UTC, por omisión 03:17) y respalda cada día; el comando por omisión del contenedor
#   backup.sh once       un respaldo ahora
#   backup.sh diario     un respaldo y, si toca, la restauración de prueba (Helm)
#   backup.sh ensayo     solo la restauración de prueba, si toca
#   backup.sh list       los respaldos que hay
#   backup.sh prune      aplica BACKUP_KEEP
#   BACKUP_VERIFICAR=1 (apagado por omisión): tras cada respaldo corre verificar.sh, que restaura aparte y mira filas y
#     archivos. Su resultado no cambia el del respaldo.
#   backup.sh estimar    cuántos KB puede ocupar de más la copia que viene; solo mira
# Variables: PGHOST/PGUSER/PGDATABASE/PGPASSWORD (las de libpq), JIG_HOME (/jigd/home), JIGHUB_DATA (/jighub-data), BACKUP_DIR (/backups),
#   BACKUP_KEEP (14: cuántas copias como mucho), BACKUP_MIN_FREE_PCT (15: disco que tiene que quedar libre tras copiar) y BACKUP_MAX_PCT (35: parte del disco
#     que orienta cuántas copias guardar; nunca impide copiar). Antes de copiar solo se borra algo si sin ello la nueva no cabe, sin
#     bajar de 2 buenas; si ni así cabe no se borra nada ni se copia, y `once` sale con 3. El resto de copias sobrantes se borra
#     con la nueva ya completa. Si queda poco sitio lo dice el archivo aviso_sitio de BACKUP_STATUS_DIR.
#     Ni el número, ni el tope, ni la falta de sitio borran la copia más nueva que tenga usuarios, ni las de BACKUP_CONSERVAR
#     (nombres de carpeta separados por «:»; el servidor pone ahí el respaldo previo a la última actualización).
#   BACKUP_REQUEST_FILE (JIGHUB_DATA/pedir-respaldo): lo escribe jighub al pedir un respaldo desde la web. `loop` mira cada
#     BACKUP_POLL (60) segundos y, si es más nuevo que el último atendido, respalda. Solo cuenta su fecha: no se lee.
#   S3_BUCKET y las RCLONE_CONFIG_S3_* (remoto «s3» de rclone; sin RCLONE_CONFIG_S3_TYPE no se copia S3),
#   OFFSITE_ENDPOINT/OFFSITE_BUCKET/OFFSITE_ACCESS_KEY/OFFSITE_SECRET_KEY (opcionales: copia cada respaldo a un S3 externo, p. ej. R2;
#     si está configurada y falla, el respaldo local queda pero NO se anota last_success y `once` sale con 2; si queda completo
#     salvo algún proyecto que jig no pudo copiar, tampoco se anota y sale con 4),
#   BACKUP_HEARTBEAT_URL (opcional: se le hace GET al terminar bien, para un monitor tipo healthchecks.io),
#   BACKUP_ENSAYO_DIAS (7; 0 la apaga: cada cuántos días se prueba a restaurar la copia más nueva, con «restore.sh --probar»; en
#     el servidor con systemd lo hace «jighub-servidor.sh semanal», no este guion),
#   BACKUP_STATUS_DIR (/status; opcional: ahí se escriben last_attempt, last_success y last_failure, en segundos desde 1970, y
#   last_success_info: «<last_success> <bytes> comprobado». jighub los monta de solo lectura: los enseña en /admin/respaldos y
#   expone los dos primeros como jighub_backup_last_*_timestamp_seconds; además last_success se copia a BACKUP_DIR).
# Para rehacer la instalación en otra máquina (opcionales; los pone deploy/linux/jighub-servidor.sh):
#   BACKUP_INFO (líneas que se añaden a INFO.txt: las versiones de jighub y jig), BACKUP_AJUSTES (contenido de ajustes.env: los
#   ajustes SIN secretos) y JIGHUB_DESCARGAS (carpeta del instalador de jig publicado, que va archivo a archivo en
#   descargas/: cada versión publicada se guarda una sola vez).
set -euo pipefail

BACKUP_DIR="${BACKUP_DIR:-/backups}"
KEEP="${BACKUP_KEEP:-14}"
JIG_HOME="${JIG_HOME:-/jigd/home}"
JIGHUB_DATA="${JIGHUB_DATA:-/jighub-data}"
BACKUP_STATUS_DIR="${BACKUP_STATUS_DIR:-/status}"
LIBRE_PCT="${BACKUP_MIN_FREE_PCT:-15}"
TOPE_PCT="${BACKUP_MAX_PCT:-35}"
PEDIDO="${BACKUP_REQUEST_FILE:-$JIGHUB_DATA/pedir-respaldo}"
PARCIAL="" # la copia a medias de esta pasada
DE_ANTES="" # los proyectos que jig no pudo copiar en esta pasada y van como estaban en la copia anterior
SIN_COPIA="" # los que tampoco estaban en ella
log() { printf '%s backup: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

# Constancia legible desde fuera: un número por archivo, escrito entero y renombrado (nunca se lee a medias). 0644 para que lo lea
# jighub (otro usuario) desde un volumen de solo lectura. Con BACKUP_STATUS_DIR inexistente no se hace nada.
mark() { # nombre epoch
  [ -d "$BACKUP_STATUS_DIR" ] || return 0
  printf '%s\n' "$2" > "$BACKUP_STATUS_DIR/.$1.tmp" && chmod 0644 "$BACKUP_STATUS_DIR/.$1.tmp" && mv -f "$BACKUP_STATUS_DIR/.$1.tmp" "$BACKUP_STATUS_DIR/$1" || log "AVISO: no pude escribir $BACKUP_STATUS_DIR/$1"
}
# Si ya hay respaldos pero aún no hay constancia (primera actualización con esta función), se toma la hora de la carpeta más nueva.
seed_status() {
  local last ts
  [ -d "$BACKUP_STATUS_DIR" ] && [ ! -e "$BACKUP_STATUS_DIR/last_success" ] || return 0
  last=""
  for ts in "$BACKUP_DIR"/jighub-*; do   # el glob sale en orden: queda el más nuevo
    if [[ -d "$ts" && "$ts" != *.partial ]]; then last="$ts"; fi
  done
  [ -n "$last" ] || return 0
  ts=$(basename "$last"); ts=${ts#jighub-}
  ts=$(date -u -d "${ts:0:4}-${ts:4:2}-${ts:6:2} ${ts:9:2}:${ts:11:2}:${ts:13:2}" +%s 2>/dev/null) || return 0
  mark last_success "$ts"
}

# Ni un fallo ni una señal dejan una copia a medias ocupando disco.
limpiar_parcial() {
  [ -z "$PARCIAL" ] || rm -rf "$PARCIAL"
  PARCIAL=""
}
trap limpiar_parcial EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

kb_de() { du -sk "$@" 2>/dev/null | awk '{ s += $1 } END { print s + 0 }'; }
buenas() { # las copias completas, de la más vieja a la más nueva (el glob sale en orden)
  local d
  for d in "$BACKUP_DIR"/jighub-*; do
    if [[ -d "$d" && "$d" != *.partial ]]; then echo "$d"; fi
  done
}
sobrantes() { buenas | sed '$d' | sed '$d'; } # todas menos las 2 más nuevas
# Lo único que se puede borrar: de las sobrantes, las que no son ni la última con usuarios (una instalación vaciada que sigue
# respaldando no empuja fuera lo bueno) ni las de BACKUP_CONSERVAR.
borrables() {
  local d con_usuarios=""
  while IFS= read -r d; do
    grep -qsx 'usuarios: 0' "$d/INFO.txt" || con_usuarios="$d"
  done < <(buenas)
  while IFS= read -r d; do
    case ":${BACKUP_CONSERVAR:-}:" in *":${d##*/}:"*) continue ;; esac
    [ "$d" = "$con_usuarios" ] || echo "$d"
  done < <(sobrantes)
}
# Lo que libera borrarlas: con enlaces duros es el total menos lo que ocupan las que se quedan, no la suma de las que se van.
liberable_kb() {
  local d fuera todas=() quedan=()
  fuera=$(borrables)
  [ -n "$fuera" ] || { echo 0; return 0; }
  while IFS= read -r d; do
    todas+=("$d")
    grep -qxF "$d" <<<"$fuera" || quedan+=("$d")
  done < <(buenas)
  echo $(($(kb_de "${todas[@]}") - $(kb_de "${quedan[@]}")))
}

# compartir <nueva> <anterior>: cada archivo de «nueva» idéntico al de la misma ruta en «anterior» pasa a ser un enlace duro a
# ese. Se compara byte a byte con lo recién copiado: un archivo dañado en la anterior no pasa a la nueva.
compartir() {
  local nueva="$1" anterior="$2" lista f
  [ -d "$nueva" ] && [ -d "$anterior" ] || return 0
  lista=$(mktemp) || return 1
  (cd "$nueva" && find . -type f -print0) >"$lista" || { rm -f "$lista"; return 1; }
  while IFS= read -r -d '' f; do
    f=${f#./}
    # «-ef»: ya es el mismo archivo (lo enlazó copiar_compartiendo).
    [ -f "$anterior/$f" ] && [ ! -L "$anterior/$f" ] && [ ! "$anterior/$f" -ef "$nueva/$f" ] && cmp -s "$anterior/$f" "$nueva/$f" || continue
    ln -f "$anterior/$f" "$nueva/$f" || { rm -f "$lista"; return 1; }
  done <"$lista"
  rm -f "$lista"
}
# compartir_por_contenido <carpeta> <referencia>: cada archivo de «carpeta» igual a alguno de «referencia», se llame como se
# llame, pasa a ser un enlace a él. Para el volcado, que numera cada tabla por objeto y la renombra al migrar, y para los paquetes
# del instalador que además son adjuntos de una versión.
compartir_por_contenido() {
  [ -d "$1" ] && [ -d "$2" ] || return 0
  python3 -I - "$1" "$2" <<'PY'
import filecmp, os, sys

carpeta, referencia = sys.argv[1:]


def archivos(d):
    for raiz, _, nombres in os.walk(d):
        for n in nombres:
            p = os.path.join(raiz, n)
            if not os.path.islink(p):
                yield p, os.path.getsize(p)


por_tam = {}
for p, tam in archivos(referencia):
    por_tam.setdefault(tam, []).append(p)
for p, tam in archivos(carpeta):
    for otro in por_tam.get(tam, []):
        if os.path.samefile(otro, p):
            break
        if filecmp.cmp(otro, p, shallow=False):
            os.link(otro, p + ".enlace")
            os.replace(p + ".enlace", p)
            break
PY
}
# copiar_compartiendo <origen> <destino> <anterior>: como «cp -Rp», pero lo que no cambió ni se escribe: es un enlace al de la copia
# anterior. Sin «packages/tmp», que son subidas a medias.
copiar_compartiendo() {
  local origen="$1" destino="$2" anterior="$3" lista f
  mkdir -p "$destino" || return 1
  lista=$(mktemp) || return 1
  (cd "$origen" && find . -path ./tmp -prune -o -type f -print0) >"$lista" || { rm -f "$lista"; return 1; }
  while IFS= read -r -d '' f; do
    f=${f#./}
    [[ $f != */* ]] || [ -d "$destino/${f%/*}" ] || mkdir -p "$destino/${f%/*}" || { rm -f "$lista"; return 1; }
    if [ -f "$anterior/$f" ] && cmp -s "$anterior/$f" "$origen/$f"; then
      ln "$anterior/$f" "$destino/$f" || { rm -f "$lista"; return 1; }
    else # lo que se borró mientras tanto no se copia
      cp -p "$origen/$f" "$destino/$f" || [ ! -e "$origen/$f" ] || { rm -f "$lista"; return 1; }
    fi
  done <"$lista"
  rm -f "$lista"
}

# Los proyectos de «otra» (una carpeta de «jig backup») pasan a «base», y su MANIFEST.json los nombra todos.
unir_jigd() { # base otra
  python3 -I - "$1" "$2" <<'PY'
import json, os, sys

base, otra = sys.argv[1], sys.argv[2]


def lee(carpeta):
    with open(os.path.join(carpeta, "MANIFEST.json")) as f:
        return json.load(f)


todo, uno = lee(base), lee(otra)
for raiz, _, archivos in os.walk(otra):
    destino = os.path.normpath(os.path.join(base, os.path.relpath(raiz, otra)))
    os.makedirs(destino, exist_ok=True)
    for a in archivos:
        if raiz != otra or a != "MANIFEST.json":
            os.replace(os.path.join(raiz, a), os.path.join(destino, a))
todo["projects"] += uno["projects"]
todo["home_dirs"] = sorted(set(todo.get("home_dirs", [])) | set(uno.get("home_dirs", [])))
with open(os.path.join(base, "MANIFEST.json"), "w") as f:
    json.dump(todo, f, indent=2)
PY
}

# llevar_de_antes <jig-backup anterior> <proyecto> <carpeta nueva>: deja en «carpeta nueva» un jig-backup con ese proyecto tal como está
# en la copia anterior, en enlaces duros. Sale con 3 si la anterior no lo tiene.
llevar_de_antes() {
  [ -f "$1/MANIFEST.json" ] && [ -d "$1/projects/$2" ] || return 3
  python3 -I - "$1" "$2" "$3" <<'PY'
import json, os, sys

antes, nombre, nueva = sys.argv[1:]
with open(os.path.join(antes, "MANIFEST.json")) as f:
    todo = json.load(f)
todo["projects"] = [p for p in todo["projects"] if p["name"] == nombre]
if not todo["projects"]:
    sys.exit(3)
todo["home_dirs"] = []
origen = os.path.join(antes, "projects", nombre)
for raiz, _, archivos in os.walk(origen):
    destino = os.path.normpath(os.path.join(nueva, "projects", nombre, os.path.relpath(raiz, origen)))
    os.makedirs(destino, exist_ok=True)
    for a in archivos:
        os.link(os.path.join(raiz, a), os.path.join(destino, a), follow_symlinks=False)
with open(os.path.join(nueva, "MANIFEST.json"), "w") as f:
    json.dump(todo, f, indent=2)
PY
}

# Un «jig backup» por proyecto, y cada uno comparte con la copia anterior antes de hacer el siguiente: mientras se copia solo sobra
# en disco el proyecto en curso, no todo jigd. Queda una carpeta jig-backup como la de siempre, que «jig restore» no distingue.
# El proyecto que jig no puede copiar (un contenido dañado, un archivo que falta) no deja sin respaldo a los demás: va como estaba en
# la copia anterior, y así la poda nunca se lleva lo último bueno que hay de él. Si falla con todos, falla el respaldo.
copiar_jigd() { # carpeta nueva, copia anterior (puede faltar)
  local dir="$1" anterior="$2" antes="" base="" d p hecho rc proyectos=() fallidos=()
  for d in "$anterior"/jigd/jig-backup-*; do [ ! -d "$d" ] || antes="$d"; done
  for d in "$JIG_HOME"/projects/*; do
    # Sin project.json está a medio crear, salvo que la copia anterior ya lo tuviera.
    if [ -f "$d/project.json" ] || { [ -d "$d" ] && [ -n "$antes" ] && [ -d "$antes/projects/${d##*/}" ]; }; then proyectos+=("${d##*/}"); fi
  done
  for p in ${proyectos[@]+"${proyectos[@]}"}; do
    rm -rf "$dir/.jigd"
    if ! JIG_HOME="$JIG_HOME" jig backup "$dir/.jigd" --project "$p" >&2; then
      [ ! -d "$JIG_HOME/projects/$p" ] || fallidos+=("$p") # si no está, se borró mientras se copiaba
      continue
    fi
    hecho=""
    for d in "$dir"/.jigd/jig-backup-*; do hecho="$d"; done
    [ -f "$hecho/MANIFEST.json" ] || return 1
    [ -z "$antes" ] || compartir "$hecho/projects/$p" "$antes/projects/$p" || return 1
    if [ -z "$base" ]; then
      base="$dir/jigd/${hecho##*/}"
      mv "$hecho" "$base" || return 1
    else
      unir_jigd "$base" "$hecho" || return 1
    fi
  done
  rm -rf "$dir/.jigd"
  [ -n "$base" ] || [ ${#fallidos[@]} = 0 ] || return 1
  for p in ${fallidos[@]+"${fallidos[@]}"}; do
    rc=0
    mkdir -p "$dir/.jigd" && llevar_de_antes "$antes" "$p" "$dir/.jigd" || rc=$?
    case "$rc" in
      0) unir_jigd "$base" "$dir/.jigd" || return 1; DE_ANTES="$DE_ANTES $p"; log "AVISO: jig no pudo copiar $p; va como estaba en la copia anterior" ;;
      3) SIN_COPIA="$SIN_COPIA $p"; log "AVISO: jig no pudo copiar $p y la copia anterior no lo tiene; este respaldo va sin él" ;;
      *) return 1 ;;
    esac
    rm -rf "$dir/.jigd"
  done
  # Sin proyectos queda lo del hogar (resolvers, runners).
  [ -n "$base" ] || JIG_HOME="$JIG_HOME" jig backup "$dir/jigd" >&2
}
leer_disco() { read -r TOTAL LIBRE < <(df -Pk "$BACKUP_DIR" | awk 'NR == 2 { print $2, $4 }'); }

# Lo que hay que copiar, medido en el origen: así una base o un almacén que se multiplican de un día a otro se ven antes.
origen_kb() {
  local kb=0 base s3
  [ ! -d "$JIG_HOME/projects" ] || kb=$(kb_de "$JIG_HOME/projects")
  [ ! -f "${JIGHUB_DESCARGAS:-}/install.sh" ] || kb=$((kb + $(kb_de "$JIGHUB_DESCARGAS")))
  if [ -d "$JIGHUB_DATA" ]; then
    kb=$((kb + $(kb_de "$JIGHUB_DATA")))
    [ ! -d "$JIGHUB_DATA/trees" ] || kb=$((kb - $(kb_de "$JIGHUB_DATA/trees")))
  fi
  base=$(psql -Atc 'select pg_database_size(current_database()) / 1024' 2>/dev/null) || base=0
  if [ -n "${RCLONE_CONFIG_S3_TYPE:-}" ]; then
    s3=$(rclone size --json "s3:${S3_BUCKET:-jighub}" 2>/dev/null | sed -n 's/.*"bytes":\([0-9]*\).*/\1/p') || s3=0
    kb=$((kb + ${s3:-0} / 1024))
  fi
  echo $((kb + ${base:-0}))
}
mayor_proyecto_kb() {
  local d k mayor=0
  for d in "$JIG_HOME"/projects/*; do
    [ -f "$d/project.json" ] || continue
    k=$(kb_de "$d")
    [ "$k" -le "$mayor" ] || mayor=$k
  done
  echo "$mayor"
}
# Lo que la copia que viene puede llegar a ocupar de más. Sin una anterior, todo el origen. Con ella: lo que el origen creció, lo
# de la última que no se comparte y un 10 % (volcado, archivos comprimidos, S3) y, mientras se copia, el proyecto de jigd mayor.
estimar_kb() {
  local origen ultima total comparte=0 d nuevo
  origen=$(origen_kb)
  ultima=$(buenas | tail -n 1)
  [ -n "$ultima" ] || { echo "$origen"; return 0; }
  total=$(kb_de "$ultima")
  for d in "$ultima/jigd" "$ultima/jighub-archivos" "$ultima/descargas"; do [ ! -d "$d" ] || comparte=$((comparte + $(kb_de "$d"))); done
  nuevo=$((origen - total))
  [ "$nuevo" -gt 0 ] || nuevo=0
  echo $((nuevo + (total - comparte) * 11 / 10 + $(mayor_proyecto_kb)))
}

# abrir_sitio <KB>: antes de copiar. Primero se calcula: si ni borrando todo lo borrable cabe, no se borra nada y sale 1.
abrir_sitio() {
  local peor="$1" reserva liberable d sobra=()
  leer_disco
  reserva=$((TOTAL * LIBRE_PCT / 100))
  [ $((LIBRE - peor)) -lt "$reserva" ] || return 0 # cabe: no se toca nada hasta que la nueva esté completa
  while IFS= read -r d; do sobra+=("$d"); done < <(borrables)
  liberable=$(liberable_kb)
  if [ $((LIBRE + liberable - peor)) -lt "$reserva" ]; then
    log "no cabe: harían falta $((peor / 1024)) MB dejando libre el ${LIBRE_PCT} %; libres $((LIBRE / 1024)) de $((TOTAL / 1024)) MB y borrando lo que se puede, $((liberable / 1024)) MB más. No se borró nada. Libera disco, baja BACKUP_KEEP o pon BACKUP_PATH en un disco mayor"
    return 1
  fi
  for d in ${sobra[@]+"${sobra[@]}"}; do
    log "sitio: la copia nueva no cabe sin borrar $(basename "$d")"
    rm -rf "$d"
    leer_disco
    [ $((LIBRE - peor)) -lt "$reserva" ] || return 0
  done
  return 1
}

# Lo que la holgura de «.holgura» mengua en un día normal, en KB: la mediana de lo que menguó al día entre cada dos muestras.
# Así un salto de una sola vez (instalar, compilar) no se cuenta como si fuera a repetirse. Con menos de 3 tramos no dice nada.
ritmo_kb_dia() {
  awk 'NR > 1 && $1 > t { printf "%.0f\n", (h - $2) * 86400 / ($1 - t) } { t = $1; h = $2 }' "$BACKUP_DIR/.holgura" | sort -n |
    awk '{ v[NR] = $1 } END { if (NR >= 3) printf "%.0f\n", (v[int((NR + 1) / 2)] + v[int(NR / 2) + 1]) / 2 }'
}

# Avisa antes del límite. La holgura es lo que sobra para tener 2 copias y la siguiente dejando libre el mínimo; los días salen
# de lo que mengua en un día normal de las dos últimas semanas.
avisar_sitio() {
  local d dos=() siguiente holgura ahora ritmo dias=14 aviso=""
  leer_disco
  while IFS= read -r d; do dos+=("$d"); done < <(buenas | tail -n 2)
  siguiente=$(estimar_kb)
  holgura=$((LIBRE + $(kb_de "$BACKUP_DIR") - TOTAL * LIBRE_PCT / 100 - $(kb_de ${dos[@]+"${dos[@]}"}) - siguiente))
  ahora=$(date -u +%s)
  { # una línea por día (la última pasada de cada uno), las dos últimas semanas
    [ ! -f "$BACKUP_DIR/.holgura" ] || awk -v hoy=$((ahora / 86400)) 'int($1 / 86400) != hoy' "$BACKUP_DIR/.holgura" | tail -n 13
    echo "$ahora $holgura"
  } >"$BACKUP_DIR/.holgura.tmp"
  mv -f "$BACKUP_DIR/.holgura.tmp" "$BACKUP_DIR/.holgura"
  ritmo=$(ritmo_kb_dia)
  if [ "$holgura" -gt 0 ] && [ "${ritmo:-0}" -gt 0 ]; then dias=$((holgura / ritmo)); fi
  if [ "$dias" -lt 14 ]; then
    aviso="quedan $dias días de sitio para respaldos"
  elif [ "$holgura" -lt "$siguiente" ]; then
    aviso="queda poco sitio para respaldos: casi no caben dos copias y la siguiente"
  fi
  if [ -n "$aviso" ]; then
    log "AVISO: $aviso"
    mark aviso_sitio "$aviso"
  else
    rm -f "$BACKUP_STATUS_DIR/aviso_sitio"
  fi
}

# La verificación es aparte: falle o no, el respaldo ya salió como salió.
verificar_si_toca() {
  [ "${BACKUP_VERIFICAR:-0}" = 1 ] || return 0
  local guion
  guion="$(dirname "$0")/verificar.sh"
  [ -f "$guion" ] || { log "AVISO: BACKUP_VERIFICAR=1 pero no está $guion"; return 0; }
  bash "$guion" || true
}

do_backup() {
  local rc=0
  mkdir -p "$BACKUP_DIR" || return 1
  if command -v flock >/dev/null; then # dos a la vez se borrarían la copia a medias
    exec 8>"$BACKUP_DIR/.candado"
    flock -n 8 || { log "ya hay otro respaldo en marcha"; return 1; }
  fi
  rm -rf "$BACKUP_DIR"/jighub-*.partial
  mark last_attempt "$(date -u +%s)"
  if abrir_sitio "$(estimar_kb)"; then
    copiar || rc=$?
  else
    rc=3
  fi
  limpiar_parcial
  [ "$rc" = 0 ] || mark last_failure "$(date -u +%s)"
  exec 8>&-
  case "$rc" in 0 | 2 | 4) verificar_si_toca ;; esac # 2: falló la copia externa; 4: algún proyecto. La local está
  return "$rc"
}

# OJO: `do_backup || ...` (más abajo) desactiva `set -e` dentro de la función; por eso cada paso que puede fallar lleva su `|| return 1`.
# Sin ellos un pg_dump caído seguía adelante, escribía «listo» y daba por bueno un respaldo vacío.
copiar() {
  local ts dir now anterior sub
  DE_ANTES="" SIN_COPIA=""
  anterior=$(buenas | tail -n 1)
  ts=$(date -u +%Y%m%dT%H%M%SZ)
  dir="$BACKUP_DIR/jighub-$ts"
  PARCIAL="$dir.partial"
  mkdir -p "$dir.partial/jigd"

  # Lo purgado, también fuera de cada respaldo: restaurar uno anterior no debe devolverlo (restore.sh).
  if [ -f "$JIGHUB_DATA/purgados" ] && [ ! -L "$JIGHUB_DATA/purgados" ]; then
    # Si la unión falla (disco lleno), la guardada se queda como estaba.
    { awk 1 "$JIGHUB_DATA/purgados" && { [ ! -f "$BACKUP_DIR/purgados" ] || awk 1 "$BACKUP_DIR/purgados"; }; } |
      LC_ALL=C sort -u >"$BACKUP_DIR/purgados.tmp" || { rm -f "$BACKUP_DIR/purgados.tmp"; log "FALLÓ guardar la lista de lo purgado"; return 1; }
    mv -f "$BACKUP_DIR/purgados.tmp" "$BACKUP_DIR/purgados" || { log "FALLÓ guardar la lista de lo purgado"; return 1; }
  fi

  log "PostgreSQL → jighub.pgdump"
  # Un archivo por tabla, para que las que no cambiaron se compartan; zstd gasta mucha menos CPU que gzip.
  pg_dump --format=directory --compress=zstd:3 --no-owner --file="$dir.partial/jighub.pgdump" || { log "FALLÓ pg_dump"; return 1; }
  pg_restore --list "$dir.partial/jighub.pgdump" >/dev/null || { log "FALLÓ: el volcado no se puede leer"; return 1; }   # que el archivo se pueda leer

  # `jig backup` exige un hogar con projects/ (un jigd recién instalado, sin proyectos, aún no lo tiene).
  if [ -d "$JIG_HOME/projects" ]; then
    log "jigd → jig backup, proyecto a proyecto (verifica cada blob por hash)"
    copiar_jigd "$dir.partial" "$anterior" || { log "FALLÓ jig backup"; return 1; }
  else
    log "jigd: el hogar $JIG_HOME aún no tiene proyectos; se omite"
  fi

  if [ -d "$JIGHUB_DATA" ]; then
    log "datos de jighub → jighub-data.tar.gz (sin la caché de árboles, que se reconstruye, ni las exportaciones e importaciones de issues, que caducan)"
    tar -C "$JIGHUB_DATA" --exclude='./pedir-respaldo*' --exclude=./trees --exclude=./recepcion --exclude=./exportaciones --exclude=./importaciones-issues --exclude=./releases --exclude=./packages --exclude=./runs --exclude=./subidas -czf "$dir.partial/jighub-data.tar.gz" . || { log "FALLÓ tar de los datos de jighub"; return 1; }
    # Lo grande que no cambia una vez escrito va archivo a archivo, fuera del tar, para compartirse entre respaldos.
    for sub in releases packages runs; do
      [ ! -d "$JIGHUB_DATA/$sub" ] || copiar_compartiendo "$JIGHUB_DATA/$sub" "$dir.partial/jighub-archivos/$sub" "$anterior/jighub-archivos/$sub" ||
        { log "FALLÓ copiar $sub"; return 1; }
    done
  fi

  if [ -f "${JIGHUB_DESCARGAS:-}/install.sh" ]; then
    log "instalador de jig publicado → descargas/"
    copiar_compartiendo "$JIGHUB_DESCARGAS" "$dir.partial/descargas" "$anterior/descargas" || { log "FALLÓ copiar el instalador publicado"; return 1; }
  fi
  if [ -n "${BACKUP_AJUSTES:-}" ]; then
    printf '%s\n' "$BACKUP_AJUSTES" >"$dir.partial/ajustes.env" || { log "FALLÓ ajustes.env"; return 1; }
  fi

  if [ -n "${RCLONE_CONFIG_S3_TYPE:-}" ]; then
    log "archivos S3 → s3/"
    mkdir -p "$dir.partial/s3"
    rclone sync --quiet "s3:${S3_BUCKET:-jighub}" "$dir.partial/s3" >&2 || { log "FALLÓ rclone sync de S3"; return 1; }
  fi

  compartir "$dir.partial" "$anterior" && compartir_por_contenido "$dir.partial/jighub.pgdump" "$anterior/jighub.pgdump" &&
    compartir_por_contenido "$dir.partial/descargas" "$dir.partial/jighub-archivos/releases" || { log "FALLÓ compartir con el respaldo anterior"; return 1; }

  {
    echo "jighub-backup 1"
    echo "creado: $ts"
    echo "postgres: $(psql -Atc 'show server_version' 2>/dev/null || echo desconocido)"
    echo "migraciones: $(psql -Atc 'select max(version_id) from goose_db_version' 2>/dev/null || echo desconocido)"
    # «usuarios: 0» es una instalación recién hecha: restore.sh no la toma como «latest».
    echo "usuarios: $(psql -Atc 'select count(*) from users' 2>/dev/null || echo desconocido)"
    [ -z "$DE_ANTES" ] || echo "de la copia anterior:$DE_ANTES"
    [ -z "$SIN_COPIA" ] || echo "sin copia:$SIN_COPIA"
    [ -z "${BACKUP_INFO:-}" ] || printf '%s\n' "$BACKUP_INFO"
  } > "$dir.partial/INFO.txt"
  (cd "$dir.partial" && find . -type f ! -name MANIFEST.sha256 -print0 | sort -z | xargs -0 sha256sum > MANIFEST.sha256) || { log "FALLÓ el MANIFEST"; return 1; }
  # Se relee lo escrito: un respaldo que no coincide con sus sumas no cuenta.
  (cd "$dir.partial" && sha256sum -c --quiet MANIFEST.sha256) >&2 || { log "FALLÓ la comprobación de las sumas"; return 1; }
  mv "$dir.partial" "$dir" || return 1
  PARCIAL=""
  log "listo: $dir ($(du -sh "$dir" | cut -f1))"

  if [ -n "${OFFSITE_ENDPOINT:-}" ]; then
    local v faltan=""
    for v in OFFSITE_BUCKET OFFSITE_ACCESS_KEY OFFSITE_SECRET_KEY; do [ -n "${!v:-}" ] || faltan="$faltan $v"; done
    if [ -n "$faltan" ]; then
      log "FALLÓ la copia externa: OFFSITE_ENDPOINT está puesta y falta:$faltan (en .env). El respaldo local quedó en $dir, pero no se anota como bueno"
      prune
      avisar_sitio
      return 2
    fi
    log "copia externa → S3"
    RCLONE_CONFIG_OFFSITE_TYPE=s3 RCLONE_CONFIG_OFFSITE_PROVIDER=Other RCLONE_CONFIG_OFFSITE_ENDPOINT="$OFFSITE_ENDPOINT" \
      RCLONE_CONFIG_OFFSITE_ACCESS_KEY_ID="$OFFSITE_ACCESS_KEY" RCLONE_CONFIG_OFFSITE_SECRET_ACCESS_KEY="$OFFSITE_SECRET_KEY" \
      rclone copy --quiet "$dir" "offsite:$OFFSITE_BUCKET/$(basename "$dir")" >&2 || {
        log "FALLÓ la copia externa; el respaldo local quedó en $dir, pero no se anota como bueno"
        prune
        avisar_sitio
        return 2
      }
  fi
  if [ -n "$DE_ANTES$SIN_COPIA" ]; then
    log "FALLÓ copiar algún proyecto:$DE_ANTES$SIN_COPIA. Lo demás está en $dir, pero no se anota como bueno. Mira qué tienen con «jighubd --check»"
    prune
    avisar_sitio
    return 4
  fi
  # last_success es «hay un respaldo completo»: con copia externa configurada, solo si también salió.
  now=$(date -u +%s)
  # Antes que last_success: quien lee solo cree este dato si lleva la misma hora.
  mark last_success_info "$now $(($(kb_de "$dir") * 1024)) comprobado"
  mark last_success "$now"
  printf '%s\n' "$now" > "$BACKUP_DIR/last_success"
  prune
  avisar_sitio
  if [ -n "${BACKUP_HEARTBEAT_URL:-}" ]; then curl -fsS -m 10 "$BACKUP_HEARTBEAT_URL" >/dev/null || true; fi
}

# Cuántas se guardan, ya con la nueva completa: hasta BACKUP_KEEP, y menos si pasan de BACKUP_MAX_PCT o no dejan el mínimo
# libre. Nunca menos de 2, ni las que «borrables» deja fuera.
prune() {
  local vieja
  rm -rf "$BACKUP_DIR"/jighub-*.partial
  while [ "$(buenas | wc -l)" -gt 2 ]; do
    leer_disco
    if [ "$(buenas | wc -l)" -le "$KEEP" ] && [ "$(kb_de "$BACKUP_DIR")" -le $((TOTAL * TOPE_PCT / 100)) ] &&
      [ "$LIBRE" -ge $((TOTAL * LIBRE_PCT / 100)) ]; then
      return 0
    fi
    vieja=$(borrables | sed -n 1p)
    [ -n "$vieja" ] || return 0
    log "borrando el viejo $(basename "$vieja")"
    rm -rf "$vieja"
  done
}

# La copia más nueva se restaura aparte y se tira, cada BACKUP_ENSAYO_DIAS y cada vez que toca mientras falle. Deja
# restauracion_ok o restauracion_fallo en BACKUP_STATUS_DIR: jighub lo enseña en /admin/respaldos y avisa del fallo. Sin sitio o
# sin permiso para crear la base temporal no prueba nada y lo dice en el registro.
ensayo() {
  local dias="${BACKUP_ENSAYO_DIAS:-7}" ahora hecho ultima puede base jigd tmp
  case "$dias" in '' | *[!0-9]*) dias=7 ;; esac
  [ "$dias" != 0 ] && [ -d "$BACKUP_STATUS_DIR" ] || return 0
  # Un fallo de verificar.sh (mira también los archivos) solo lo quita él: esta prueba no lo ve.
  ! grep -qs '^la verificación del respaldo' "$BACKUP_STATUS_DIR/restauracion_fallo" || return 0
  ahora=$(date -u +%s)
  hecho=$(cat "$BACKUP_STATUS_DIR/restauracion_ok" 2>/dev/null) || hecho=0
  case "$hecho" in '' | *[!0-9]*) hecho=0 ;; esac
  # Una hora de margen: la pasada diaria no cae al segundo.
  if [ ! -f "$BACKUP_STATUS_DIR/restauracion_fallo" ] && [ $((ahora - hecho)) -lt $((dias * 86400 - 3600)) ]; then return 0; fi
  ultima=$(buenas | tail -n 1)
  [ -n "$ultima" ] || return 0
  puede=$(psql -d postgres -Atc 'select rolcreatedb or rolsuper from pg_roles where rolname = current_user' 2>/dev/null) || puede=""
  [ "$puede" = t ] || { log "sin restauración de prueba: el usuario de PostgreSQL no puede crear la base temporal"; return 0; }
  # Sitio: la base otra vez y su WAL (con contenedores, en el mismo disco que las copias) y el hogar de jigd en la temporal.
  base=$(psql -Atc 'select pg_database_size(current_database()) / 1024' 2>/dev/null) || base=0
  jigd=$(kb_de "$ultima/jigd")
  tmp=$(df -Pk "${TMPDIR:-/tmp}" | awk 'NR == 2 { print $4 }')
  leer_disco
  if [ $((LIBRE - ${base:-0} * 2)) -lt $((TOTAL * LIBRE_PCT / 100)) ] || [ "${tmp:-0}" -lt $((jigd + jigd / 5)) ]; then
    log "sin restauración de prueba: no hay sitio para otra copia de la base y de jigd"
    return 0
  fi
  log "restauración de prueba de $(basename "$ultima")"
  if bash "$(dirname "$0")/restore.sh" --probar "$ultima"; then
    rm -f "$BACKUP_STATUS_DIR/restauracion_fallo"
    mark restauracion_ok "$(date -u +%s)"
  else
    log "FALLÓ la restauración de prueba"
    mark restauracion_fallo "la restauración de prueba de $(basename "$ultima") falló"
    return 1
  fi
}

seconds_until() { # HH:MM UTC
  local now target
  now=$(date -u +%s)
  target=$(date -u -d "today ${1}" +%s)
  [ "$target" -le "$now" ] && target=$((target + 86400))
  echo $((target - now))
}

# Hay un pedido de la web sin atender. Lo atendido se recuerda en BACKUP_DIR: el pedido puede estar en un volumen de solo lectura.
pedido_pendiente() {
  [ -f "$PEDIDO" ] || return 1
  [ ! -e "$BACKUP_DIR/.pedido_atendido" ] || [ "$PEDIDO" -nt "$BACKUP_DIR/.pedido_atendido" ]
}
# Se anota antes de copiar: lo que se pida mientras tanto pide otro.
atender_pedido() {
  [ -f "$PEDIDO" ] || return 0
  mkdir -p "$BACKUP_DIR" && touch -r "$PEDIDO" "$BACKUP_DIR/.pedido_atendido" || log "AVISO: no pude anotar el pedido"
}

case "${1:-loop}" in
  once) do_backup || exit $? ;; # con `set -e` y la trampa EXIT, el bash 3.2 de macOS perdería el código
  # Una pasada solo si la web pidió un respaldo (Helm: un CronJob cada pocos minutos).
  pedido) pedido_pendiente || exit 0; atender_pedido; do_backup || exit $? ;;
  diario) do_backup || exit $?; ensayo || true ;; # el ensayo fallido queda en su marca, no repite el respaldo
  ensayo) ensayo || exit $? ;;
  list) ls -1d "$BACKUP_DIR"/jighub-* 2>/dev/null | sort || true ;;
  prune) prune ;;
  estimar) estimar_kb || true ;; # «|| true»: como en do_backup, un archivo que se va a media medida no la corta
  loop)
    seed_status
    log "programado cada día a las ${BACKUP_HORA:-03:17} UTC; se conservan $KEEP"
    [ "${BACKUP_ON_START:-1}" = 1 ] && [ -z "$(ls -d "$BACKUP_DIR"/jighub-* 2>/dev/null | head -1)" ] && {
      log "no hay respaldos: hago el primero ahora"
      # PostgreSQL puede estar aún terminando su primer arranque («recovery mode»): se reintenta unas veces antes de rendirse hasta mañana.
      for i in 1 2 3 4; do do_backup && break; [ -z "$(buenas)" ] || break; log "FALLÓ el respaldo inicial (intento $i de 4)"; sleep 30; done
    }
    while true; do
      siguiente=$(($(date -u +%s) + $(seconds_until "${BACKUP_HORA:-03:17}")))
      # Primero se espera: aunque no se pudiera anotar un pedido, entre dos respaldos pasa al menos BACKUP_POLL.
      while sleep "${BACKUP_POLL:-60}"; [ "$(date -u +%s)" -lt "$siguiente" ] && ! pedido_pendiente; do :; done
      ! pedido_pendiente || log "respaldo pedido desde jighub"
      atender_pedido
      do_backup || log "FALLÓ el respaldo (se reintenta mañana)"
      ensayo || true
    done ;;
  *) echo "uso: backup.sh loop|once|diario|ensayo|pedido|list|prune|estimar" >&2; exit 2 ;;
esac
