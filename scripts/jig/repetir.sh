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

exec go test -p 3 -count=1 -run "$re" "$@"
