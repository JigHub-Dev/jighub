#!/usr/bin/env bash
# Repite solo las pruebas que fallaron ([verify] rerun de jig.toml): repetir.sh '<expresión de pruebas>' <paquete>…
# Los nombres son datos: van entrecomillados a `go test` y ningún paquete puede parecer una opción.
set -euo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/env.sh"
cd "$JIG_ROOT"

re=${1:?falta la expresión de pruebas}
shift
(($#)) || { echo "repetir.sh: faltan los paquetes" >&2; exit 2; }
for p in "$@"; do
	[[ $p != -* ]] || { echo "repetir.sh: paquete no válido: $p" >&2; exit 2; }
done

# Un tronco recién exportado no trae lo generado; uno anterior a generar.sh ya lo traía.
[[ ! -f scripts/generar.sh ]] || bash scripts/generar.sh

# Su propio PostgreSQL, como la batería: carpeta de esta corrida y el primer puerto libre desde 54331, aparte del de la
# batería (24330) y del de quien prueba a mano (54329). Al salir se para y se borra.
export JIGHUB_PG_CARPETA=${JIGHUB_PRUEBAS:-$HOME/.jighub-pruebas}/pg-repetir.$$ JIGHUB_PG_PUERTO=54331
. scripts/jig/pg-memoria.sh "repetir.$$" 54331
. scripts/jig/pg.sh
tirar_pg() {
	pg_ctl -D "$PG" -m immediate -w stop >/dev/null 2>&1 || true
	rm -rf "$PG" "$PG.log" "$PG.candado"
}
al_salir() {
	local estado=$?
	tirar_pg
	exit "$estado"
}
trap al_salir EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
# Un puerto ocupado hace fallar el arranque: se prueba con el siguiente.
until arrancar_pg; do
	if ((PUERTO_PG >= 54340)); then
		tail -n 5 "$PG.log" >&2 2>/dev/null || true
		echo "repetir.sh: PostgreSQL no arranca" >&2
		exit 3
	fi
	tirar_pg
	((++PUERTO_PG))
done
usar_base repetir

# Sin exec: al terminar hay que parar PostgreSQL. La salida es la de go test.
go test -p 3 -count=1 -run "$re" "$@"
