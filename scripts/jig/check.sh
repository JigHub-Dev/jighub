#!/usr/bin/env bash
# La prueba más barata de que el árbol compila: genera lo que falte, compila todo y pasa go vet.
set -euo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/env.sh"
cd "$JIG_ROOT"
nice -n 10 bash scripts/generar.sh
nice -n 10 go build -p 4 ./...
nice -n 10 go vet -p 4 ./...
