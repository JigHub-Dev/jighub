#!/usr/bin/env bash
# Construye la imagen de jigd (y la CLI jig) para Linux desde el código de jig, que vive en jig mismo (proyecto `jig`).
# Mientras jig no publique su propia imagen, este es el camino. Uso:
#   deploy/construir-jigd.sh [etiqueta]            etiqueta por omisión: localhost/jighub/jigd:dev
#   PLATFORMS=linux/amd64,linux/arm64 PUSH=1 deploy/construir-jigd.sh registro.ejemplo.com/jighub/jigd:0.1.0
# Variables: DOCKER_CLI (por omisión docker, o docker.lima si no hay docker), JIG_BIN (por omisión jig del PATH o ~/.jig/bin/jig),
#            JIG_SRC (carpeta de la exportación; por omisión una temporal bajo ~/.cache que se borra al terminar), JIG_PROJECT
#            (por omisión jig), JIG_REF (@N de jig que se exporta; por omisión el de scripts/jig/JIG_VERSION, y el verde
#            del momento si no está), CARGO_BUILD_JOBS (trabajos de cargo, para máquinas con poca memoria).
#            Con Lima, JIG_SRC debe estar dentro de $HOME: es lo único que la VM ve.
source "$(dirname "$0")/lib.sh"
TAG="${1:-localhost/jighub/jigd:dev}"
JIG_BIN="${JIG_BIN:-$(command -v jig || echo "$HOME/.jig/bin/jig")}"
if [ -n "${JIG_SRC:-}" ]; then
  SRC="$JIG_SRC"
else
  # No en $TMPDIR: en macOS queda fuera de $HOME y la VM de Lima no lo ve.
  mkdir -p "$HOME/.cache"
  SRC="$(mktemp -d "$HOME/.cache/jighub-jig-src.XXXXXX")"
  trap 'rm -rf "$SRC"' EXIT
fi

if [ -z "$(ls -A "$SRC" 2>/dev/null)" ]; then
  echo "== exportando el código de jig a $SRC"
  # La imagen lleva el jig con que se probó esta versión de jighub.
  if [ -z "${JIG_REF:-}" ] && [ -f "$ROOT/scripts/jig/JIG_VERSION" ]; then
    JIG_REF=$(tr -d '[:space:]' <"$ROOT/scripts/jig/JIG_VERSION")
  fi
  "$JIG_BIN" export --skip-export-scan --project "${JIG_PROJECT:-jig}" ${JIG_REF:+"$JIG_REF"} "$SRC" >/dev/null
fi

guardar_jigd_anterior "$TAG"

args=(-f deploy/jigd/Dockerfile --build-context "deploy=deploy/jigd" -t "$TAG")
tx=$(printf '%s' "${JIG_REF:-}" | sed -n 's/^[@v]*\([0-9][0-9]*\).*/\1/p') # v<C>@<K> → C
if [ -n "$tx" ]; then args+=(--build-arg "JIG_BUILD_TX=$tx"); fi
if [ -n "${PLATFORMS:-}" ]; then args+=(--platform "$PLATFORMS"); fi
if [ -n "${CARGO_BUILD_JOBS:-}" ]; then args+=(--build-arg "CARGO_BUILD_JOBS=$CARGO_BUILD_JOBS"); fi
if [ "${PUSH:-0}" = 1 ]; then args+=(--push); elif [ -z "${PLATFORMS:-}" ] || [[ "$PLATFORMS" != *,* ]]; then args+=(--load); fi
echo "== construyendo $TAG (compilar jig en release tarda unos minutos)"
docker_cmd buildx build "${args[@]}" "$SRC"
echo "== listo: $TAG"
