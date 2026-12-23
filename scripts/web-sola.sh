#!/usr/bin/env bash
# Compila internal/web sin nada al lado, porque cada copia gasta 4–6 GB. Antes compila sus dependencias en paralelo; lo que
# venga después la saca de la caché. Uso: web-sola.sh <hilos> [banderas de go build, las mismas que las de después]
set -eu
n=${1:-3}
shift
deps=$(go list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./internal/web | grep -v '/internal/web$')
# shellcheck disable=SC2086
go build -p "$n" "$@" $deps
go build -p 1 "$@" ./internal/web
