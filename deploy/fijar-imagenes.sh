#!/usr/bin/env bash
# Fija por digest las imágenes de terceros (FROM, image:, S3_IMAGE=) o sustituye el que ya llevan, aunque esté mal escrito:
# la etiqueta se queda y el digest pasa a ser el que hoy publica Docker Hub. Correrlo antes de cada release y revisar el
# cambio: así entran los parches de las imágenes, que con el digest fijo ya no llegan solos. Para subir de versión se cambia
# la etiqueta a mano y se corre otra vez. No necesita Docker: solo curl y perl.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

ARCHIVOS=(Dockerfile docker-compose.yml deploy/jigd/Dockerfile deploy/backup/Dockerfile deploy/linux/construir.sh
  deploy/coolify/docker-compose.yml deploy/.env.example .github/workflows/ci.yml .github/workflows/a11y.yml
  deploy/ensayo/textos-hostiles.sh)
# No todas las copias del árbol traen todos.
presentes=()
for f in "${ARCHIVOS[@]}"; do [[ ! -f $f ]] || presentes+=("$f"); done
ARCHIVOS=("${presentes[@]}")

# Dónde puede ir el nombre de una imagen. Las nuestras (localhost/…, ${JIGD_IMAGE}) no se fijan aquí.
export ANTES='^(?:FROM (?:--platform=\S+ )?|\s*image: (?:\$\{[A-Z0-9_]+:-)?|S3_IMAGE=|.*\$\{ATAQUE_IMAGEN:-|docker_cmd run .*:ro" )'

# digest <repositorio> <etiqueta>: el del índice multiarquitectura.
digest() {
  local repo=$1 tag=$2 token
  [[ $repo == */* ]] || repo=library/$repo
  token=$(curl -fsS "https://auth.docker.io/token?service=registry.docker.io&scope=repository:$repo:pull" |
    sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
  curl -fsSI -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json' \
    "https://registry-1.docker.io/v2/$repo/manifests/$tag" |
    tr -d '\r' | awk -F': ' 'tolower($1) == "docker-content-digest" { print $2 }'
}

imagenes=$(perl -ne 'print "$1\n" if /$ENV{ANTES}((?!localhost\/)[a-z0-9][a-z0-9_.\/-]*:[A-Za-z0-9_.-]+)/' "${ARCHIVOS[@]}" | sort -u)
[[ -n $imagenes ]] || { echo "fijar-imagenes: no encontré ninguna imagen" >&2; exit 1; }
for img in $imagenes; do
  d=$(digest "${img%:*}" "${img##*:}")
  [[ $d =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "fijar-imagenes: sin digest para $img" >&2; exit 1; }
  echo "$img@$d"
  IMG=$img DIGEST=$d perl -pi -e 's/($ENV{ANTES})\Q$ENV{IMG}\E(?:\@[^\s"\x27}]*)?(?![A-Za-z0-9_.\@-])/$1$ENV{IMG}\@$ENV{DIGEST}/' "${ARCHIVOS[@]}"
done
