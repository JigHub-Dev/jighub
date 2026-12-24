#!/usr/bin/env bash
# Corre cargo sobre motor/ con las bibliotecas de un @N del tronco de jig: entre versiones, motor/ trabaja contra él y no
# contra la última etiqueta. La ruta solo existe mientras dura la orden: nunca queda escrita en el proyecto.
#   motor/con-jig.sh <carpeta con jig @N> <orden de cargo> [argumentos]
# La carpeta sale de jighub.dev, siempre con el número (el proyecto local «jig» está parado en @608):
#   scripts/release/exportar-jig.sh @618 /tmp/jig-618
#   JIGHUBD_JIG_N=618 motor/con-jig.sh /tmp/jig-618 test -j 3 -- --test-threads=3
# El «jig @N» de «jighubd --version» sale de JIGHUBD_JIG_N.
set -euo pipefail
[ $# -ge 2 ] || { sed -n '2,8p' "${BASH_SOURCE[0]}" >&2; exit 2; }
motor="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
jig="$(cd "$1" 2>/dev/null && pwd)" || { echo "con-jig: no existe la carpeta $1" >&2; exit 2; }
shift
[ -d "$jig/crates/jig-net" ] || { echo "con-jig: $jig no es una exportación de jig con la biblioteca separada" >&2; exit 2; }
case "$jig/" in "$motor"/* | "${motor%/motor}"/*) echo "con-jig: la exportación va fuera del proyecto" >&2; exit 2 ;; esac

tmp="$(mktemp -d)"
lock="$motor/Cargo.lock"
# Con un [patch], el Cargo.lock que escribe cargo no fija ninguna versión de jig: se deja como estaba.
if [ -f "$lock" ]; then cp "$lock" "$tmp/antes"; else cp "$jig/Cargo.lock" "$lock"; fi
restaurar() {
  if [ -f "$tmp/antes" ]; then cp "$tmp/antes" "$lock"; else rm -f "$lock"; fi
  rm -rf "$tmp"
}
trap restaurar EXIT

{
  echo '[patch."https://github.com/jighub-dev/jig"]'
  for c in jig-server jig-net jig-types jig-fs; do
    printf '%s = { path = "%s/crates/%s" }\n' "$c" "$jig" "$c"
  done
} >"$tmp/parche.toml"

cd "$motor"
# `--config` va detrás de la orden: delante no llega a las que son otro programa, como `cargo clippy`.
orden="$1"
shift
JIGHUBD_PARCHE="$tmp/parche.toml" cargo "$orden" --config "$tmp/parche.toml" "$@"
