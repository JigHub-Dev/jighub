#!/usr/bin/env bash
# Restaura un respaldo: para jighub y jigd, repone la base, el almacén de jigd, los datos de jighub y S3, y arranca de nuevo.
#   deploy/restaurar.sh [latest|jighub-20261221T031700Z] [--solo db|jigd|datos|s3 ...] [--salvar <id> ... --por <usuario>]
# Enseña antes los proyectos borrados del todo que el respaldo trae de vuelta y que jighub dejará cerrados; --salvar: ese no.
# Antes de parar nada dice qué se pierde y desde qué hora, y pide escribirlo (lo pregunta restore.sh, igual que en Coolify y Helm).
# OJO, LO DE AHORA SE PIERDE (base, datos de jighub y archivos S3); solo el hogar de jigd queda aparte, como home.previo-<fecha>
# dentro del volumen jigd-data. Si importa, antes deploy/respaldar.sh. «latest» salta los respaldos de una instalación sin usuarios.
source "$(dirname "$0")/lib.sh"
which_backup="${1:-latest}"; [ $# -gt 0 ] && shift
case "$which_backup" in latest|/*) ;; *) which_backup="/backups/$which_backup" ;; esac
opciones="$*"

exigir_curl
exigir_docker
exigir_env
# Sin ellas fallaría ya con todo parado: en un servidor nuevo hay que construirlas antes.
for s in jighub jigd backup; do
  ! falta_imagen "$s" || {
    echo "Falta la imagen $(imagen "$s"): construye antes (JIG_SRC=… deploy/construir-jigd.sh y después «docker compose build jighub backup»). No he parado nada." >&2
    exit 1
  }
done

# Antes de parar nada: un nombre mal escrito no debe dejar jighub parado. Los respaldos viven en un volumen, así que se mira desde dentro.
# «latest» se resuelve aquí una sola vez: se restaura el mismo que se confirma, aunque entre medias se haga otro.
# Sin entrada estándar, para no gastar la respuesta a la confirmación cuando llega por una tubería.
rc=0
resuelto="$(dc --profile restaurar run --rm --no-deps -T --entrypoint bash restaurar -c '
  if [ "$1" = latest ]; then # la misma regla que restore.sh
    set -- "$(for d in /backups/jighub-*; do [[ "$d" == *.partial ]] || grep -qsx "usuarios: 0" "$d/INFO.txt" || printf "%s\n" "$d"; done | tail -1)"
  fi
  [ -f "$1/MANIFEST.sha256" ] || exit 3
  printf "%s" "$1"' _ "$which_backup" </dev/null)" || rc=$?
case "$rc" in
  0) ;;
  3) echo "no encuentro un respaldo completo en $which_backup: no he parado nada. Los que hay: deploy/respaldar.sh list" >&2; exit 1 ;;
  *) echo "no pude mirar los respaldos (el error, arriba): no he parado nada." >&2; exit 1 ;;
esac

dc --profile restaurar run --rm --no-deps restaurar --preguntar "$resuelto" "$@" || {
  echo "no he parado nada. Si dice «no existe el respaldo: --preguntar», la imagen de respaldos es anterior a este guion: usa el de su versión o «docker compose build backup»" >&2
  exit 1; }

# La restauración necesita PostgreSQL y el S3 en marcha.
dc up -d --wait db s3 || { echo "PostgreSQL o el S3 no arrancan («docker compose logs db s3»): no he parado jighub ni tocado los datos." >&2; exit 1; }
fase=parado
al_salir() { # código
  [ "$1" -ne 0 ] || return 0
  if [ "$fase" = parado ]; then
    echo "La restauración no terminó y jighub, jigd y los respaldos están parados." >&2
    echo "Si arriba dice que no tocó nada, vuelve a como estaba: docker compose up -d" >&2
    echo "Si ya había empezado, corrige la causa y repite antes de arrancar nada: deploy/restaurar.sh ${resuelto##*/}${opciones:+ $opciones}" >&2
  else
    echo "Los datos ya están restaurados; lo que falla es arrancar: mira «docker compose logs db jighub jigd», corrige y «docker compose up -d» (no hace falta restaurar otra vez)." >&2
  fi
}
trap 'al_salir $?' EXIT
echo "== parando jighub, jigd y el programador de respaldos"
dc stop jighub jigd backup
echo "== restaurando $resuelto"
dc --profile restaurar run --rm restaurar --confirmado "$resuelto" "$@"
fase=arrancando
echo "== arrancando de nuevo"
dc up -d
esperar_listo 300
echo "listo. Comprueba con: curl -fsS $(env_get JIGHUB_BASE_URL http://localhost:8080)/listo"
