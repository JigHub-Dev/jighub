#!/usr/bin/env bash
# Comprueba que un respaldo se puede restaurar, sin parar ni tocar nada: restaura la base en una temporal y el hogar de jigd en
# una carpeta temporal, y los borra. Hace falta sitio para otra copia de ambos.
#   deploy/probar-restauracion.sh [latest|jighub-20261221T031700Z]
source "$(dirname "$0")/lib.sh"
which_backup="${1:-latest}"
case "$which_backup" in latest|/*) ;; *) which_backup="/backups/$which_backup" ;; esac
dc --profile restaurar run --rm --no-deps -T restaurar --probar "$which_backup" </dev/null
