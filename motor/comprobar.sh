#!/usr/bin/env bash
# Lo que se mira de motor/ antes de una versión, sin compilar: scripts/publico/version.sh lo corre.
#   motor/comprobar.sh
# Falla si queda un [patch] o una dependencia de jig por ruta, si las etiquetas de jig no son una sola, si se activa
# la feature `person` o si Cargo.lock no fija esa etiqueta. También si la capa de red de esa etiqueta no es la que
# dice red-de-jig.tsv (lee el código de jig que descargó cargo; si no está, lo descarga).
# Mientras jighubd use algo de jig que aún no tiene etiqueta pública, red-de-jig.tsv lo declara en una línea
# «# exportacion: v<C>@<K>» (o «@<N>» del tronco principal, mientras no haya tronco de versión) y la red se compara
# con esa exportación (JIG_EXPORT=<carpeta> si ya está hecha; si no, se trae de jighub.dev). La línea sobra, y se
# rechaza, cuando la etiqueta fijada llega a <C> (o a <N>).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
fallo() { echo "motor/comprobar: $*" >&2; exit 1; }
manifiestos=(Cargo.toml jighubd/Cargo.toml)

! grep -En '^[[:space:]]*\[(patch|replace)' "${manifiestos[@]}" || fallo "quedan secciones [patch] o [replace]"
[ ! -e .cargo ] || fallo "hay un motor/.cargo: su configuración no viaja con el proyecto"
! grep -En '^[[:space:]]*jig[a-z-]*[[:space:]]*=.*path[[:space:]]*=' "${manifiestos[@]}" || fallo "jig entra por ruta"
! grep -En '^[^#]*["/]person"' "${manifiestos[@]}" || fallo "la feature person no se activa nunca en motor/"
grep -Eq '^jig-server[[:space:]]*=.*default-features[[:space:]]*=[[:space:]]*false' Cargo.toml ||
  fallo "jig-server va con default-features = false"
etiquetas="$(sed -n 's/^jig-[a-z-]*[[:space:]]*=.*jighub-dev\/jig".*tag[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' Cargo.toml | sort -u)"
[ "$(printf '%s\n' "$etiquetas" | grep -c .)" = 1 ] || fallo "las dependencias de jig no llevan una sola etiqueta: $etiquetas"
[ "$(grep -Ec '^jig-[a-z-]*[[:space:]]*=' Cargo.toml)" = "$(grep -Ec '^jig-[a-z-]*[[:space:]]*=.*tag[[:space:]]*=' Cargo.toml)" ] ||
  fallo "alguna dependencia de jig no lleva etiqueta"

# Sin Cargo.lock todavía no hay versión publicada de la biblioteca: se avisa, y jighubd no se empaqueta.
if [ ! -f Cargo.lock ]; then
  echo "motor/comprobar: aviso: no hay Cargo.lock, así que jighubd aún no puede ir en una versión (README.md)" >&2
  exit 0
fi
grep -Fq "git+https://github.com/jighub-dev/jig?tag=$etiquetas#" Cargo.lock ||
  fallo "Cargo.lock no fija la etiqueta $etiquetas de jig (¿se generó con un [patch]?)"
# jighubd/src/net es una copia de la red de jig: que no se separen sin que se note.
exportacion="$(sed -nE 's/^# exportacion: ((v[0-9]+)?@[0-9]+)$/\1/p' red-de-jig.tsv)"
! grep -q '^# exportacion:' red-de-jig.tsv || [ -n "$exportacion" ] ||
  fallo "la línea «# exportacion» de red-de-jig.tsv no es v<C>@<K> ni @<N>"
if [ -n "$exportacion" ]; then
  # v<C>@<K> ya está en la etiqueta C; @<N> de principal, en la etiqueta N.
  if [[ $exportacion == v* ]]; then version="${exportacion%@*}" version="${version#v}"; else version="${exportacion#@}"; fi
  [ "$version" -gt "$etiquetas" ] ||
    fallo "la etiqueta $etiquetas ya alcanza a $exportacion: quita la línea «# exportacion» y compara con la etiqueta"
  que_red="jig $exportacion (exportación)"
  if [ -n "${JIG_EXPORT:-}" ]; then
    red="$JIG_EXPORT/crates/jig-server/src/net"
  else
    exportar=../scripts/release/exportar-jig.sh
    [ -f "$exportar" ] || fallo "aquí no está $exportar: da JIG_EXPORT=<carpeta con jig $exportacion>"
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    bash "$exportar" "$exportacion" "$tmp/jig" >/dev/null ||
      fallo "no pude exportar $exportacion de jig para comparar su red (o da JIG_EXPORT=<carpeta>)"
    red="$tmp/jig/crates/jig-server/src/net"
  fi
  [ -d "$red" ] || fallo "no encuentro la red de $exportacion en $red"
  echo "motor/comprobar: aviso: jighubd necesita costuras de jig que la etiqueta $etiquetas no tiene: compila solo" \
    "contra la exportación $exportacion (README.md) y su red se compara con ella" >&2
else
que_red="jig $etiquetas"
rev="$(sed -n "s|.*jighub-dev/jig?tag=$etiquetas#\([0-9a-f]\{7\}\).*|\1|p" Cargo.lock | head -n 1)"
red_de_jig() { ls -d "${CARGO_HOME:-$HOME/.cargo}"/git/checkouts/jig-*/"$rev"/crates/jig-server/src/net 2>/dev/null | head -n 1; }
red="$(red_de_jig)" || true
if [ -z "$red" ]; then
  cargo fetch -q --locked --manifest-path Cargo.toml || fallo "no pude descargar jig $etiquetas para comparar su red"
  red="$(red_de_jig)" || true
fi
[ -n "$red" ] || fallo "no encuentro el código de jig $etiquetas para comparar su red"
fi
suma() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
distintos=""
while IFS=$'\t' read -r dicha archivo _ que; do
  [[ $dicha == \#* || -z $dicha ]] && continue
  [ -n "$que" ] || fallo "red-de-jig.tsv: falta decir qué se hizo con $archivo"
  [ "$dicha" = - ] && continue
  { [ -f "$red/$archivo" ] && [ "$(suma "$red/$archivo")" = "$dicha" ]; } || distintos="$distintos $archivo"
done <red-de-jig.tsv
for f in "$red"/*; do
  nombre="${f##*/}"
  [ ! -d "$f" ] || nombre="$nombre/"
  cut -f2 red-de-jig.tsv | grep -Fxq "$nombre" || distintos="$distintos $nombre(nuevo)"
done
[ -z "$distintos" ] ||
  fallo "la red de $que_red no es la de red-de-jig.tsv:$distintos. Trae el cambio (README.md) o escribe por qué no, y actualiza la fila"
echo "motor/comprobar: jig $etiquetas fijado, sin person ni rutas, red al día con $que_red"
