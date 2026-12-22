#!/usr/bin/env bash
# parar-prueba.sh [nombre] [--borrar-base]: para jighub y el jigd de prueba de ese nombre y borra sus temporales.
# La base jighub_<nombre> se conserva salvo con --borrar-base.
set -euo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/comun.sh"

BORRAR_BASE=0
NOMBRE=""
for a in "$@"; do
	case "$a" in
	--borrar-base) BORRAR_BASE=1 ;;
	-*) echo "uso: parar-prueba.sh [nombre] [--borrar-base]" >&2; exit 2 ;;
	*) NOMBRE="$a" ;;
	esac
done
NOMBRE="${NOMBRE:-$(nombre_por_defecto)}"
nombre_valido "$NOMBRE"
D="$(dir_de "$NOMBRE")"
BD="$(base_de "$NOMBRE")"

parar_pid "$D/vigilante.pid"
parar_pid "$D/jighub.pid"
parar_pid "$D/jigd.pid"
if [[ -d "$D" ]]; then
	case "$D" in "$PRUEBA_TMP"/jighub-prueba-*) rm -rf "$D" ;; *) echo "ruta inesperada: $D" >&2; exit 1 ;; esac
fi
if (( BORRAR_BASE )); then
	psql -h 127.0.0.1 -d postgres -v ON_ERROR_STOP=1 -qc "drop database if exists $BD with (force)"
	echo "base $BD borrada"
else
	echo "base $BD conservada (--borrar-base la borra)"
fi
echo "entorno de prueba '$NOMBRE' parado"
