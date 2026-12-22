#!/usr/bin/env bash
# Respaldo manual o listado.   deploy/respaldar.sh [once|list|prune]   (por omisión: once)
source "$(dirname "$0")/lib.sh"
dc exec -T backup /usr/local/bin/backup.sh "${1:-once}"
