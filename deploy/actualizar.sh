#!/usr/bin/env bash
# Actualiza sin perder datos: respaldo previo, imágenes nuevas, migraciones al arrancar (goose) y comprobación de /listo.
#   deploy/actualizar.sh            construye jighub y backup desde este código (para un jigd nuevo, antes: deploy/construir-jigd.sh)
#   JIGHUB_IMAGE=registro/jighub:1.2.0 JIGD_IMAGE=... deploy/actualizar.sh   usa imágenes publicadas (en .env o en el entorno)
# Marcha atrás (las migraciones solo suben): antes de tocar nada guarda las imágenes en marcha como localhost/jighub/…:antes-<UTC> y
# dice cómo volver a ellas; después, con el código anterior, se restaura el respaldo del principio con deploy/restaurar.sh <nombre>.
# Con JIGHUB_DEPLOY_URL, JIGHUB_DEPLOY_TOKEN y JIGHUB_DEPLOY_TX (el @N que se sube) en el entorno, lo cuenta en la pestaña Entornos
# al empezar y al acabar (deploy/avisar-despliegue.sh); sin ellas no hace nada. Con ellas, antes de tocar nada se le pregunta: si
# la niega, si falta el visto bueno o si no contesta y el entorno está protegido, no se actualiza.
source "$(dirname "$0")/lib.sh"
source "$ROOT/deploy/avisar-despliegue.sh"
exigir_curl
exigir_docker
exigir_env
if construye_aqui; then
  exigir_para_construir
  exigir_sitio 4
else
  exigir_sitio 2
fi
! falta_imagen jigd || { echo "Falta la imagen $(imagen jigd), que no se construye sola: deploy/construir-jigd.sh. No se cambió nada." >&2; exit 1; }
exigir_forma_de_entrar
[ -n "$(dc ps -q backup)" ] || {
  echo "El contenedor backup no está en marcha y sin respaldo no se actualiza: «docker compose up -d backup» (si no se queda en pie, «docker compose logs backup»). Si jighub no está instalado, deploy/instalar.sh. No se cambió nada." >&2
  exit 1
}
despliegue_empieza "${JIGHUB_DEPLOY_TX:-}"
recreando=0 respaldo="" volver=""
al_salir() { # código
  if [ "$1" -ne 0 ]; then
    if [ "$recreando" = 0 ]; then
      echo "No se actualizó: jighub sigue corriendo como estaba. Corrige lo de arriba y repite." >&2
    else
      echo "La actualización no terminó: mira «docker compose ps» y «docker compose logs jighub jigd». Si la causa tiene arreglo, repite deploy/actualizar.sh." >&2
      echo "Para volver a lo de antes (pierde lo escrito desde el respaldo; guarda estas órdenes, las de otra pasada ya no sirven):" >&2
      printf '%s' "$volver" >&2
      echo "   y desde la carpeta de la versión anterior: deploy/restaurar.sh ${respaldo:-<el respaldo del principio>}" >&2
    fi
  fi
  despliegue_termina "$1"
}
trap 'al_salir $?' EXIT
motor_antes="$(dc exec -T jigd sh -c "$PREGUNTA_MOTOR" 2>/dev/null || true)"
echo "== respaldo previo"
rc=0
dc exec -T backup /usr/local/bin/backup.sh once || rc=$?
case "$rc" in
  0) ;;
  2) echo "El respaldo quedó en este servidor, pero falló la copia externa: revisa OFFSITE_* en .env (o vacíalas), «docker compose up -d backup» y repite." >&2 ;;
  3) echo "No cabe otro respaldo: libera disco, baja BACKUP_KEEP o pon BACKUP_PATH en un disco mayor, «docker compose up -d backup» y repite." >&2 ;;
  4) echo "jig no pudo copiar algún proyecto (arriba cuál): arréglalo antes de actualizar." >&2 ;;
  *) echo "El respaldo falló (el error, arriba; «docker compose logs backup db»)." >&2 ;;
esac
[ "$rc" = 0 ] || exit "$rc"
respaldo="$(dc exec -T backup /usr/local/bin/backup.sh list </dev/null | tail -1)" || respaldo=""
respaldo="${respaldo##*/}"
echo "== guardando las imágenes en marcha; para volver a ellas:"
# Se toman de los contenedores, no de las etiquetas: construir-jigd.sh ya pudo mover la de jigd. Cada pasada usa su propia marca,
# así repetir la actualización no pisa las imágenes guardadas antes.
marca="antes-$(date -u +%Y%m%dT%H%M%SZ)"
for s in jighub jigd backup; do
  cid="$(dc ps -aq "$s" | head -1)"
  [ -n "$cid" ] || continue
  id="$(docker_cmd inspect -f '{{.Image}}' "$cid")"
  if ! docker_cmd image inspect "$id" >/dev/null 2>&1; then
    echo "   $s: la imagen con la que corre ya no está (se construyó otra encima): de ella no queda cómo volver" >&2
    continue
  fi
  docker_cmd tag "$id" "localhost/jighub/$s:$marca"
  nombre="$(docker_cmd inspect -f '{{.Config.Image}}' "$cid")"
  case "$nombre" in
    *@*) linea="   $s: pon otra vez en .env $nombre" ;;
    *) linea="   docker tag localhost/jighub/$s:$marca $nombre" ;;
  esac
  echo "$linea"
  volver+="$linea"$'\n'
done
echo "   (si cambiaste nombres de imagen en .env, pon además los de antes)"
echo "== imágenes"
poner_arranque_de_jigd
# `backup` lleva el binario `jig` de la imagen de jigd: si es local se reconstruye también, para que no quede con uno viejo.
preparar_imagenes siempre
motor_llega="$(motor_de_imagen "$(imagen jigd)")"
exigir_mismo_motor "$motor_antes" "$motor_llega"
# El jigd que corría antes de pasar a jighubd se guarda con un nombre que no se mueve.
if [[ $motor_antes = "jigd "* && $motor_llega = "jighubd "* ]]; then
  docker_cmd tag "localhost/jighub/jigd:$marca" localhost/jighub/jigd:vuelta ||
    echo "Aviso: no pude guardar la imagen de jigd como localhost/jighub/jigd:vuelta" >&2
fi
echo "== recreando (jighub migra la base al arrancar; PostgreSQL, S3 y los volúmenes no se tocan)"
recreando=1
dc up -d --no-build
esperar_listo 300
echo "actualizado."
# esperar_listo ya comprobó jighub. La dirección pública es aparte: con una CA propia, o un nombre que este servidor no resuelve,
# que falle aquí no dice nada de la actualización.
base="$(env_get JIGHUB_BASE_URL http://localhost:8080)"
curl -fsS -m 10 "$base/listo" >/dev/null 2>&1 ||
  echo "Aviso: desde este servidor no pude comprobar $base/listo (nombre, certificado o proxy): míralo desde otra máquina." >&2
