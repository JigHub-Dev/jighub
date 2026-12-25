#!/usr/bin/env bash
# Compila internal/web sin nada al lado, porque cada copia gasta 4–6 GB. Antes compila sus dependencias en paralelo; lo que
# venga después la saca de la caché. Uso: web-sola.sh <hilos> [banderas de go build, las mismas que las de después]
set -eu
n=${1:-3}
[ $# -eq 0 ] || shift
deps=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/web | grep -v -E '/internal/web($|/vistas/)')
# shellcheck disable=SC2086
go build -p "$n" "$@" $deps
# Las vistas, en orden de capas y de una en una: cada una es un paquete grande de Go generado.
for v in base codigo comunidad revision admin cuentas trabajo api; do
	go build -p 1 "$@" "./internal/web/vistas/v$v"
done
go build -p 1 "$@" ./internal/web
