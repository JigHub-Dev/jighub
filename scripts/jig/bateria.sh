#!/usr/bin/env bash
# La batería completa de jighub, con una sola orden: por partes a la vez, cada una con su base.
#
#   bash scripts/jig/bateria.sh                      el árbol de esta carpeta
#   bash scripts/jig/bateria.sh ./internal/x …       solo esos paquetes (lo que elige afectadas.sh)
#   bash scripts/jig/bateria.sh --ver | --parar      ver el progreso de la que corre (o el resultado de la última), o pararla
#                                                    («--parar» nunca lanza nada y comprueba que no quede ningún proceso)
#   bash scripts/jig/bateria.sh --otra-vez           repetir aunque lo mismo ya tenga resultado
#
# Sigue corriendo aunque quien la pidió se vaya: volver a lanzar la misma orden enseña el progreso. El motor es bateria.py.
set -uo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/env.sh"
cd "$JIG_ROOT" || exit 3
motor=scripts/jig/bateria.py

# ---- Órdenes internas del motor: el PostgreSQL propio y las pruebas ----

if [[ ${1:-} == --pg || ${1:-} == --motor ]]; then
  # Su propio PostgreSQL, aparte del de quien prueba a mano (54329): lo que uno escribe a disco frena al otro.
  export JIGHUB_PG_PUERTO=54330 JIGHUB_PG_CARPETA=$JIGHUB_PRUEBAS/pg-bateria
  . scripts/jig/pg-memoria.sh bateria 54330
  # En disco, las copias de una batería entera se acumulan (más de 40 GB) y llenan la máquina: sin sitio de sobra, cada una
  # se borra al terminar su prueba.
  (($(df -Pk "$HOME" | awk 'NR == 2 { print int($4 / 1048576) }') >= 100)) || export JIGHUB_PRUEBAS_BORRAR=1
  . scripts/jig/pg.sh
fi

# Bases nuevas en cada corrida. Nadie más usa este PostgreSQL: tirarlo entero no hace esperar, y borrar una a una los
# cientos de copias que deja una corrida, minutos. Al terminar se tira también, para devolver el disco y la memoria.
tirar_pg() {
  pg_ctl -D "$PG" -m immediate -w stop >/dev/null 2>&1
  # Son cientos de miles de archivos: se apartan y se borran por detrás.
  [[ ! -d $PG ]] || mv "$PG" "$PG.tirar.$$.$SECONDS"
  # Sin la marca de la corrida: al terminar se mata lo que la lleve, y este borrado tiene que acabar.
  (env -u JIGHUB_BATERIA nice -n 19 rm -rf "$PG".tirar.* </dev/null >/dev/null 2>&1 &)
}

case ${1:-} in
  --pg)
    if [[ $2 == tirar ]]; then
      tirar_pg
      exit 0
    fi
    tirar_pg
    arrancar_pg || exit 3
    exit 0
    ;;
  --motor)
    shift
    usar_jig_fijado || exit 1
    export GOMAXPROCS=$HILOS
    # Las plantillas de proyecto prueban su comando con las herramientas que haya.
    [[ ! -d $HOME/.cargo/bin ]] || export PATH=$PATH:$HOME/.cargo/bin
    exec python3 "$motor" motor "$@"
    ;;
esac

# ---- Desde quien la pide ----

accion=correr paquetes=() otra=()
[[ ${JIGHUB_OTRA_VEZ:-} != 1 ]] || otra=(--otra-vez)
for a in "$@"; do
  case $a in
    --ver) accion=adjunta ;;
    --parar) accion=parar ;;
    --otra-vez) export JIGHUB_OTRA_VEZ=1 && otra=(--otra-vez) ;;
    ./*) paquetes+=("$a") ;;
    *) echo "no entiendo «${a}» (ver el principio de scripts/jig/bateria.sh)" >&2 && exit 2 ;;
  esac
done
local_raiz=${JIGHUB_PRUEBAS:-$HOME/.jighub-bateria}

if [[ $accion != correr ]]; then
  estado=100
  if [[ -d $local_raiz/bateria ]]; then
    python3 "$motor" "$accion" "$local_raiz/bateria"
    estado=$?
  fi
  ((estado != 100)) || echo "no hay ninguna batería"
  exit $estado
fi

patrones=()
for p in "${SIN_GENERADOS[@]}"; do [[ $p == --exclude ]] || patrones+=(--exclude "$p"); done
llave=$(python3 "$motor" llave "${patrones[@]}" -- ${paquetes[@]+"${paquetes[@]}"}) || exit 3
# Si ya corre (o terminó sin que nadie lo viera) con lo mismo, se enseña esa.
if ((${#otra[@]} == 0)) && [[ -d $local_raiz/bateria ]]; then
  python3 "$motor" adjunta "$local_raiz/bateria" "$llave"
  estado=$?
  ((estado == 100)) || exit $estado
fi
usar_jig_fijado || exit 1
export JIGHUB_PRUEBAS=$local_raiz
mkdir -p "$local_raiz"
exec python3 "$motor" lanzar "$local_raiz/bateria" --llave "$llave" ${otra[@]+"${otra[@]}"} ${paquetes[@]+"${paquetes[@]}"}
