#!/usr/bin/env bash
# Respaldo manual o listado.   deploy/respaldar.sh [once|list|prune]   (por omisión: once)
source "$(dirname "$0")/lib.sh"
orden="${1:-once}"
exigir_docker
exigir_env
if [ -z "$(dc ps -q backup)" ]; then
  # La lista hace falta justo cuando está todo parado, después de una restauración cortada.
  if [ "$orden" = list ]; then dc run --rm --no-deps -T backup list </dev/null; exit; fi
  echo "El contenedor backup no está en marcha: «docker compose up -d backup» y repite; si no se queda en pie, «docker compose logs backup»." >&2
  exit 1
fi
dc exec -T backup /usr/local/bin/backup.sh "$orden"
