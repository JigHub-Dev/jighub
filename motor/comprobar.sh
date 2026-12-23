#!/usr/bin/env bash
# Lo que se mira de motor/ antes de una versión, sin compilar: scripts/publico/version.sh lo corre.
#   motor/comprobar.sh
# Falla si queda un [patch] o una dependencia de jig por ruta, si las etiquetas de jig no son una sola, si se activa
# la feature `person` o si Cargo.lock no fija esa etiqueta.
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
etiquetas="$(sed -n 's/^jig-[a-z-]*[[:space:]]*=.*commonriskpro\/jig".*tag[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' Cargo.toml | sort -u)"
[ "$(printf '%s\n' "$etiquetas" | grep -c .)" = 1 ] || fallo "las dependencias de jig no llevan una sola etiqueta: $etiquetas"
[ "$(grep -Ec '^jig-[a-z-]*[[:space:]]*=' Cargo.toml)" = "$(grep -Ec '^jig-[a-z-]*[[:space:]]*=.*tag[[:space:]]*=' Cargo.toml)" ] ||
  fallo "alguna dependencia de jig no lleva etiqueta"

# Sin Cargo.lock todavía no hay versión publicada de la biblioteca: se avisa, y jighubd no se empaqueta.
if [ ! -f Cargo.lock ]; then
  echo "motor/comprobar: aviso: no hay Cargo.lock, así que jighubd aún no puede ir en una versión (README.md)" >&2
  exit 0
fi
grep -Fq "git+https://github.com/commonriskpro/jig?tag=$etiquetas#" Cargo.lock ||
  fallo "Cargo.lock no fija la etiqueta $etiquetas de jig (¿se generó con un [patch]?)"
echo "motor/comprobar: jig $etiquetas, sin person ni rutas"
