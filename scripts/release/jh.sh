#!/usr/bin/env bash
# jh de una versión, para la imagen y el paquete de Linux (share/jh): jh-{linux,macos}-{x86_64,arm64}.tar.gz (dentro, «jh»), sus .sha256 y el
# instalador install-jh.sh con la versión escrita. No sube nada.
#   bash scripts/release/jh.sh <versión: N o C-rK> <carpeta de salida>
# La carpeta no lleva nada más: lo que sobre, quien publica lo rechaza. Lo llama deploy/linux/construir.sh.
set -euo pipefail
[[ $# == 2 ]] || { echo "uso: bash scripts/release/jh.sh <versión> <carpeta de salida>" >&2; exit 2; }
VERSION=$1
[[ $VERSION =~ ^[0-9]+(-r[0-9]+)?$ ]] || { echo "jh.sh: versión no válida: $VERSION" >&2; exit 2; }
mkdir -p "$2"
SALIDA=$(cd "$2" && pwd)
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

tmp=$(mktemp -d "${TMPDIR:-/tmp}/jh.XXXXXX")
trap 'rm -rf "${tmp:?}"' EXIT
mkdir "$tmp/out"

suma() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi; }
# Sin el usuario ni el grupo de quien corta dentro del paquete.
if tar --version | grep -q GNU; then sin_duenio=(--owner=0 --group=0 --numeric-owner); else sin_duenio=(--uid 0 --gid 0 --uname '' --gname '' --no-xattrs); fi

for par in linux:x86_64:amd64 linux:arm64:arm64 macos:x86_64:amd64 macos:arm64:arm64; do
  IFS=: read -r os arch goarch <<<"$par"
  goos=$os
  [[ $os != macos ]] || goos=darwin
  dir=$tmp/$os-$arch
  mkdir "$dir"
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -p 3 -trimpath \
    -ldflags "-s -w -X jighub/internal/terminal.Version=$VERSION" -o "$dir/jh" ./cmd/terminal </dev/null
  chmod 755 "$dir/jh"
  nombre=jh-$os-$arch.tar.gz
  COPYFILE_DISABLE=1 tar "${sin_duenio[@]}" -czf "$tmp/out/$nombre" -C "$dir" jh
  (cd "$tmp/out" && suma "$nombre" >"$nombre.sha256")
  echo "empaquetado $nombre"
done

sed "s|^JH_DEFAULT_VERSION=''\$|JH_DEFAULT_VERSION='$VERSION'|" scripts/release/install-jh.sh >"$tmp/out/install-jh.sh"
grep -qx "JH_DEFAULT_VERSION='$VERSION'" "$tmp/out/install-jh.sh" || { echo "jh.sh: no pude fijar la versión en install-jh.sh" >&2; exit 1; }
sh -n "$tmp/out/install-jh.sh"

chmod 644 "$tmp/out"/*
mv -f "$tmp/out"/* "$SALIDA/"
echo "jh $VERSION en $SALIDA (no se ha subido nada)"
