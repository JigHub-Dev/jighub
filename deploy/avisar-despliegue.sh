# shellcheck shell=bash
# Pregunta a jighub antes de una subida y la cuenta en la pestaña Entornos de un proyecto (docs/diseno/despliegues.md). No
# se ejecuta solo: lo cargan los guiones que actualizan una instalación. Compatible con el bash 3.2 de macOS.
#
# Solo actúa si el entorno trae alguna de las dos, y entonces hacen falta las dos:
#   JIGHUB_DEPLOY_URL     la API del proyecto, p. ej. https://jighub.dev/api/v1/projects/ORG/jighub
#   JIGHUB_DEPLOY_TOKEN   token con project.read y project.deploy. Nunca sale en la línea de órdenes ni en pantalla.
# Opcional: JIGHUB_DEPLOY_ENV (entorno; por omisión «produccion»).
#
# despliegue_empieza devuelve 1, y la subida no debe seguir, si jighub la niega, si queda pendiente de visto bueno, o si no
# contesta y el entorno está protegido (o no se puede saber si lo está). Quien lo carga corre con `set -e` y no tapa el código.
# Tras el visto bueno en la web se vuelve a lanzar la subida: encuentra ese pedido y lo usa. Lo que falle al cerrar el
# despliegue (despliegue_termina), con la subida ya hecha, solo se avisa.

# Nada de lo que toca el token se traza, aunque la subida corra con `bash -x`: se apaga la traza y se deja como estaba.
_despliegue_sin_traza() {
  { local traza="${-//[^x]/}"; set +x; } 2>/dev/null
  local r=0
  "$@" || r=$?
  [ -z "$traza" ] || set -x
  return "$r"
}

# El token se guarda en una variable sin exportar: así no llega a ningún programa que se lance después (docker, limactl, ssh).
_despliegue_guardar() {
  _despliegue_token="${JIGHUB_DEPLOY_TOKEN-}"
  unset JIGHUB_DEPLOY_TOKEN
}
_despliegue_sin_traza _despliegue_guardar
_despliegue_id=""

_despliegue_nota() { echo "Aviso: jighub: $1" >&2; }
_despliegue_parar() { echo "jighub: la subida NO sigue: $1" >&2; return 1; }

# _despliegue_api <ruta tras la base> [cuerpo JSON]: el token entra por la entrada estándar de curl. Deja la respuesta en
# _despliegue_cuerpo y el código HTTP en _despliegue_codigo (000: no contestó).
_despliegue_api() {
  local salida nl=$'\n' datos
  datos=()
  [ $# -lt 2 ] || datos=(-H 'Content-Type: application/json' --data-binary "$2")
  salida=$(printf 'header = "Authorization: Bearer %s"\n' "$_despliegue_token" |
    curl -K - -sS -m 15 -w '\n%{http_code}' ${datos[@]+"${datos[@]}"} "${JIGHUB_DEPLOY_URL%/}$1" 2>/dev/null) || salida="${nl}000"
  _despliegue_codigo="${salida##*"$nl"}"
  _despliegue_cuerpo="${salida%"$nl"*}"
}
_despliegue_bien() { [[ "$_despliegue_codigo" == 2[0-9][0-9] ]]; }

# _despliegue_falla <entorno> <protegido: si|no> <qué se intentaba>: tras una llamada sin 2xx. 0 si la subida puede seguir:
# solo cuando jighub no contesta (000 o 5xx) y se sabe que el entorno no está protegido.
_despliegue_falla() {
  local motivo
  case "$_despliegue_codigo" in
    000 | 5[0-9][0-9]) ;;
    *)
      motivo=$(printf '%s' "$_despliegue_cuerpo" | sed -nE 's/.*"message":"(([^"\\]|\\.)*)".*/\1/p') || motivo=""
      _despliegue_parar "negó $3 (HTTP $_despliegue_codigo). ${motivo:-Sin explicación.}"
      return 1
      ;;
  esac
  if [ "$2" = no ]; then
    _despliegue_nota "no contesta al $3 (HTTP $_despliegue_codigo); $1 no está protegido y la subida sigue."
    return 0
  fi
  _despliegue_parar "no contesta al $3 (HTTP $_despliegue_codigo) y $1 está protegido, o no se puede saber. Hace falta que conteste."
}

_despliegue_estado() {
  _despliegue_api "/deployments/$_despliegue_id/status" "{\"state\":\"$1\"}"
  _despliegue_bien || _despliegue_nota "el despliegue no quedó como «$1» (HTTP $_despliegue_codigo)."
}

# despliegue_empieza <@N que se sube>
despliegue_empieza() { _despliegue_sin_traza _despliegue_pedir "$@"; }
_despliegue_pedir() {
  local tx="${1#@}" entorno="${JIGHUB_DEPLOY_ENV:-produccion}" protegido fila patron
  [ -n "${JIGHUB_DEPLOY_URL:-}" ] || [ -n "$_despliegue_token" ] || return 0
  [ -n "${JIGHUB_DEPLOY_URL:-}" ] || { _despliegue_parar "falta JIGHUB_DEPLOY_URL."; return 1; }
  [ -n "$_despliegue_token" ] || { _despliegue_parar "falta JIGHUB_DEPLOY_TOKEN."; return 1; }
  case "$JIGHUB_DEPLOY_URL" in
    https://* | http://localhost[:/]* | http://127.0.0.1[:/]*) ;;
    *) _despliegue_parar "JIGHUB_DEPLOY_URL tiene que ser https."; return 1 ;;
  esac
  [[ "$_despliegue_token" =~ ^[A-Za-z0-9_.-]+$ ]] || { _despliegue_parar "JIGHUB_DEPLOY_TOKEN tiene caracteres que no valen."; return 1; }
  [[ "$tx" =~ ^[1-9][0-9]*$ ]] || { _despliegue_parar "falta saber qué @N se sube (JIGHUB_DEPLOY_TX)."; return 1; }
  [[ "$entorno" =~ ^[a-z0-9-]+$ ]] || { _despliegue_parar "JIGHUB_DEPLOY_ENV no es un nombre de entorno."; return 1; }

  # ¿Está protegido? Se mira antes de pedir nada. El orden de los campos es el de la API (name, url, order, protected).
  _despliegue_api /environments
  _despliegue_bien || { _despliegue_falla "$entorno" "?" "consultar los entornos"; return; }
  patron='"name":"'"$entorno"'",("url":"([^"\\]|\\.)*",)?"order":-?[0-9]+,"protected":(true|false)'
  fila=$(printf '%s' "$_despliegue_cuerpo" | grep -oE "$patron" | head -n 1) || fila=""
  case "$fila" in
    *'"protected":false') protegido=no ;;
    *'"protected":true') protegido=si ;;
    *) _despliegue_parar "no hay ningún entorno «${entorno}»: créalo en los ajustes del proyecto o corrige JIGHUB_DEPLOY_ENV."; return 1 ;;
  esac

  # Si ya hay un pedido abierto de este @N (el que se aprobó en la web tras el intento anterior), se usa ese.
  patron='\{"id":"[0-9a-f-]{36}","environment":"'"$entorno"'","tx":'"$tx"',"state":"(pedido|autorizado)"'
  _despliegue_api "/deployments?environment=$entorno&limit=50"
  _despliegue_bien || { _despliegue_falla "$entorno" "$protegido" "consultar los despliegues"; return; }
  fila=$(printf '%s' "$_despliegue_cuerpo" | grep -oE "$patron" | head -n 1) || fila=""
  if [ -z "$fila" ]; then
    _despliegue_api /deployments "{\"environment\":\"$entorno\",\"tx\":$tx}"
    _despliegue_bien || { _despliegue_falla "$entorno" "$protegido" "pedir el despliegue de @$tx"; return; }
    fila=$(printf '%s' "$_despliegue_cuerpo" | grep -oE "$patron" | head -n 1) || fila=""
    [ -n "$fila" ] || { _despliegue_parar "no entendí su respuesta al pedir @$tx."; return 1; }
  fi
  case "$fila" in
    *'"state":"autorizado"') ;;
    *)
      _despliegue_parar "@$tx en $entorno está pendiente de visto bueno. Falta que una persona (no quien lo pidió) lo apruebe en la web, en Entornos; después vuelve a lanzar la subida."
      return 1
      ;;
  esac
  _despliegue_id=$(printf '%s' "$fila" | grep -oE '[0-9a-f-]{36}' | head -n 1)
  _despliegue_api "/deployments/$_despliegue_id/status" '{"state":"en_curso"}'
  if ! _despliegue_bien; then
    _despliegue_falla "$entorno" "$protegido" "empezar el despliegue de @$tx" || { _despliegue_id=""; return 1; }
    return 0
  fi
  echo "== jighub: @$tx en $entorno, en curso"
}

# despliegue_termina <código de salida de la subida>
despliegue_termina() { _despliegue_sin_traza _despliegue_cerrar "$@"; }
_despliegue_cerrar() {
  [ -n "$_despliegue_id" ] || return 0
  if [ "$1" -eq 0 ]; then _despliegue_estado correcto; else _despliegue_estado fallido; fi
  _despliegue_id=""
}
