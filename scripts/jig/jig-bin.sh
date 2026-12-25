#!/usr/bin/env bash
# El jig y jigd con que se prueba contra un jigd real son los de la versión de scripts/jig/JIG_VERSION, nunca los
# instalados. Imprime la carpeta que los tiene para esa plataforma; todo lo demás va a la salida de errores.
# Salen de ~/jig-releases/<N>/ (o JIG_RELEASES) y, si esa versión no está ahí, se compilan una vez con el guion de versiones de jig, si
# este árbol lo trae (cada plataforma donde sepa hacerlo ese guion) y quedan en ~/jig-releases/pruebas/<plataforma>/<N>/.
# Uso: jig-bin.sh <macos-arm64|linux-x86_64>
set -uo pipefail
plat=${1:?uso: jig-bin.sh macos-arm64|linux-x86_64}
. "$(dirname "${BASH_SOURCE[0]}")/version.sh"
fallo() {
  echo "NO HAY jig $jig_ref para $plat: $*" >&2
  exit 1
}
[[ $version =~ ^[0-9]+(-r[0-9]+)?$ ]] || fallo "scripts/jig/JIG_VERSION tiene que ser @N o v<C>@<K>"

RAIZ=${JIG_RELEASES:-$HOME/jig-releases}
dir=$RAIZ/bin/$version/$plat
listo() { [[ -x $dir/jig && -x $dir/jigd ]]; }
listo && { echo "$dir"; exit 0; }
mkdir -p "$RAIZ/bin/$version" || fallo "no puedo escribir en $RAIZ"

paquete() {
  local p
  for p in "$RAIZ/$version" "$RAIZ/pruebas/$plat/$version"; do
    [[ -f $p/jig-$plat.tar.gz ]] && echo "$p/jig-$plat.tar.gz" && return 0
  done
  return 1
}

# Un solo preparador a la vez por versión y plataforma.
candado=$RAIZ/bin/$version/.candado-$plat
until mkdir "$candado" 2>/dev/null; do
  pid=$(cat "$candado/pid" 2>/dev/null)
  if [[ -n $pid ]] && ! kill -0 "$pid" 2>/dev/null; then rm -rf "${candado:?}"; else sleep 2; fi
done
echo $$ >"$candado/pid"
tmp=""
trap 'rm -rf "${candado:?}" ${tmp:+"$tmp"}' EXIT
listo && { echo "$dir"; exit 0; }
tmp=$(mktemp -d "$RAIZ/bin/$version/.nuevo.XXXXXX") || fallo "no puedo crear una carpeta temporal"

if ! tgz=$(paquete); then
  echo "jig $jig_ref para $plat no está en $RAIZ: lo compilo (solo esta vez)" >&2
  jig=$HOME/.jig/bin/jig
  armar=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)/deploy/jig/release-build.sh
  [[ -f $armar ]] || fallo "este árbol no sabe compilarlo: pon jig y jigd en una carpeta y dila en JIGHUB_JIG_DIR"
  # Sin exigir que esté verificado: son binarios para probar, no para publicar.
  JIG=$jig JIG_TARGETS=$plat JIG_RELEASES=$RAIZ/pruebas/$plat JIG_ALLOW_UNVERIFIED=1 \
    sh "$armar" "$jig_ref" >&2 || fallo "no compiló (mira arriba)"
  tgz=$(paquete) || fallo "la compilación no dejó el paquete"
fi

mkdir "$tmp/bin" && tar -xzf "$tgz" -C "$tmp/bin" jig jigd || fallo "$tgz está dañado"
rm -rf "${dir:?}" && mv "$tmp/bin" "$dir" && listo || fallo "no pude dejarlo en $dir"
echo "$dir"
