# shellcheck shell=bash
# Cuenta una subida a la pestaña Entornos de un proyecto (docs/diseno/despliegues.md). No se ejecuta solo: lo cargan
# los guiones que actualizan una instalación. Compatible con el bash 3.2 de macOS.
#
# Solo actúa si el entorno trae las dos:
#   JIGHUB_DEPLOY_URL     la API del proyecto, p. ej. https://jighub.dev/api/v1/projects/ORG/jighub
#   JIGHUB_DEPLOY_TOKEN   token con project.read y project.deploy. Nunca sale en la línea de órdenes ni en pantalla.
# Opcional: JIGHUB_DEPLOY_ENV (entorno; por omisión «produccion»).
#
# Un fallo al contarlo nunca para la subida. Si el entorno pide visto bueno, el pedido queda apuntado y la subida no lo espera.

# Nada de lo que toca el token se traza, aunque la subida corra con `bash -x`: se apaga la traza y se deja como estaba.
_despliegue_sin_traza() {
  { local traza="${-//[^x]/}"; set +x; } 2>/dev/null
  "$@"
  [ -z "$traza" ] || set -x
}

# El token se guarda en una variable sin exportar: así no llega a ningún programa que se lance después (docker, limactl, ssh).
_despliegue_guardar() {
  _despliegue_token="${JIGHUB_DEPLOY_TOKEN-}"
  unset JIGHUB_DEPLOY_TOKEN
}
_despliegue_sin_traza _despliegue_guardar
_despliegue_id=""

_despliegue_nota() { echo "Aviso: no pude contar el despliegue en jighub: $1" >&2; }

# _despliegue_api <ruta tras la base> <cuerpo JSON>: el token entra por la entrada estándar de curl.
_despliegue_api() {
  printf 'header = "Authorization: Bearer %s"\n' "$_despliegue_token" |
    curl -K - -fsS -m 15 -H 'Content-Type: application/json' --data-binary "$2" "${JIGHUB_DEPLOY_URL%/}$1" 2>/dev/null
}

_despliegue_estado() {
  _despliegue_api "/deployments/$_despliegue_id/status" "{\"state\":\"$1\"}" >/dev/null || _despliegue_nota "no quedó como «$1»."
}

# despliegue_empieza <@N que se sube>
despliegue_empieza() { _despliegue_sin_traza _despliegue_pedir "$@"; }
_despliegue_pedir() {
  local tx="${1#@}" entorno="${JIGHUB_DEPLOY_ENV:-produccion}" respuesta estado
  [ -n "${JIGHUB_DEPLOY_URL:-}" ] && [ -n "$_despliegue_token" ] || return 0
  case "$JIGHUB_DEPLOY_URL" in
    https://* | http://localhost[:/]* | http://127.0.0.1[:/]*) ;;
    *) _despliegue_nota "JIGHUB_DEPLOY_URL tiene que ser https."; return 0 ;;
  esac
  [[ "$_despliegue_token" =~ ^[A-Za-z0-9_.-]+$ ]] || { _despliegue_nota "el token tiene caracteres que no valen."; return 0; }
  [[ "$tx" =~ ^[1-9][0-9]*$ ]] || { _despliegue_nota "no sé qué @N se sube (JIGHUB_DEPLOY_TX)."; return 0; }
  [[ "$entorno" =~ ^[a-z0-9-]+$ ]] || { _despliegue_nota "JIGHUB_DEPLOY_ENV no es un nombre de entorno."; return 0; }
  respuesta=$(_despliegue_api /deployments "{\"environment\":\"$entorno\",\"tx\":$tx}") || {
    _despliegue_nota "no aceptó el pedido de @$tx en $entorno."
    return 0
  }
  _despliegue_id=$(printf '%s' "$respuesta" | sed -n 's/.*"id":"\([0-9a-f-]\{36\}\)".*/\1/p') || _despliegue_id=""
  [ -n "$_despliegue_id" ] || { _despliegue_nota "no entendí la respuesta."; return 0; }
  estado=$(printf '%s' "$respuesta" | sed -n 's/.*"state":"\([a-z_]*\)".*/\1/p') || estado=""
  if [ "$estado" = autorizado ]; then
    _despliegue_estado en_curso
    echo "== jighub: @$tx en $entorno, en curso"
  else
    echo "Aviso: $entorno pide visto bueno y esta subida no lo espera. El pedido de @$tx queda abierto en la web." >&2
    _despliegue_id=""
  fi
}

# despliegue_termina <código de salida de la subida>
despliegue_termina() { _despliegue_sin_traza _despliegue_cerrar "$@"; }
_despliegue_cerrar() {
  [ -n "$_despliegue_id" ] || return 0
  if [ "$1" -eq 0 ]; then _despliegue_estado correcto; else _despliegue_estado fallido; fi
  _despliegue_id=""
}
