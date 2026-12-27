#!/usr/bin/env bash
# De cero a jighub funcionando: crea .env con secretos nuevos, construye (o baja) las imágenes y arranca todo.
#   deploy/instalar.sh                                       local: http://localhost:8080
#   deploy/instalar.sh --url https://jighub.ejemplo.com --jigd-url https://jigd.ejemplo.com --bind 0.0.0.0   (con un proxy con TLS delante)
#   deploy/instalar.sh --url http://localhost:18080 --port 18080            si el 8080 ya está ocupado
# Es idempotente: si .env ya existe no lo toca (solo aplica lo que pases con --url/--jigd-url si .env aún no existe).
# El primer dueño se registra en el navegador (/registro, con passkey). Con una IP como dirección no hay passkeys: hace falta un
# proveedor (GitHub) y el dueño se crea con «jighub admin crear-dueno» (al terminar se dice cuál de los dos toca).
source "$(dirname "$0")/lib.sh"

url="" jigd_url="" bind="" port=""
while [ $# -gt 0 ]; do
  case "$1" in
    --url | --jigd-url | --bind | --port) [ -n "${2:-}" ] || { echo "a $1 le falta su valor (deploy/instalar.sh --help). No se cambió nada." >&2; exit 2; } ;;
  esac
  case "$1" in
    --url) url="$2"; shift 2 ;;
    --jigd-url) jigd_url="$2"; shift 2 ;;
    --bind) bind="$2"; shift 2 ;;
    --port) port="$2"; shift 2 ;;
    -h|--help) sed -n '2,6p' "$ROOT/deploy/instalar.sh"; exit 0 ;;
    *) echo "opción desconocida: $1" >&2; exit 2 ;;
  esac
done
url="${url%/}" jigd_url="${jigd_url%/}"
for v in "$url" "$jigd_url"; do
  [ -z "$v" ] || [[ "$v" =~ ^https?://[^/]+$ ]] || { echo "«${v}» no vale: se espera http://nombre o https://nombre, con puerto si lo lleva y sin ruta. No se cambió nada." >&2; exit 2; }
done
[ -z "$port" ] || { [[ "$port" =~ ^[0-9]{1,5}$ ]] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ]; } || { echo "--port «${port}» no es un puerto. No se cambió nada." >&2; exit 2; }

exigir_curl
exigir_docker
if [ -f .env ]; then
  # Un .env que ya está no se toca: opciones que digan otra cosa se perderían sin que se notara.
  sin_aplicar=""
  [ -z "$url" ] || [ "$(env_get JIGHUB_BASE_URL)" = "$url" ] || sin_aplicar+=" JIGHUB_BASE_URL=$url"
  [ -z "$jigd_url" ] || [ "$(env_get JIGD_PUBLIC_URL)" = "$jigd_url" ] || sin_aplicar+=" JIGD_PUBLIC_URL=$jigd_url"
  [ -z "$bind" ] || [ "$(env_get JIGHUB_BIND)" = "$bind" ] || sin_aplicar+=" JIGHUB_BIND=$bind"
  [ -z "$port" ] || [ "$(env_get JIGHUB_PORT)" = "$port" ] || sin_aplicar+=" JIGHUB_PORT=$port"
  [ -z "$sin_aplicar" ] || { echo "Ya hay .env y las opciones no lo cambian. Edita .env y pon:$sin_aplicar  Después repite sin opciones. No se cambió nada." >&2; exit 1; }
  exigir_env
elif docker_cmd volume inspect "${COMPOSE_PROJECT_NAME}_pgdata" >/dev/null 2>&1; then
  echo "No hay .env, pero sí datos de una instalación anterior (volumen ${COMPOSE_PROJECT_NAME}_pgdata): con secretos nuevos no se abrirían. Copia aquí el .env de esa instalación y repite (si se perdió: docs/DESPLIEGUE.md, «Si se pierde el .env»); para montar otra aparte, COMPOSE_PROJECT_NAME=otro delante. No se cambió nada." >&2
  exit 1
fi
gb=2
if construye_aqui; then exigir_para_construir; fi
if falta_imagen jigd; then
  exigir_codigo_de_jig
  gb=8
elif falta_imagen jighub || falta_imagen backup; then
  gb=5
fi
exigir_sitio "$gb"
JIGHUB_PORT="${JIGHUB_PORT:-$port}" JIGHUB_BIND="${JIGHUB_BIND:-$bind}" exigir_puertos

if [ ! -f .env ]; then
  # Con solo --port, la dirección local lleva ese puerto: con la del 8080 no habría passkeys.
  [ -z "$port" ] || [ -n "$url" ] || [ -n "${JIGHUB_BASE_URL:-}" ] || url="http://localhost:$port"
  command -v python3 >/dev/null 2>&1 || { echo "falta python3, que hace falta para crear .env (o créalo a mano: copia deploy/.env.example a .env y rellena POSTGRES_PASSWORD, S3_SECRET_KEY, JIGHUB_METRICS_TOKEN y JIGHUB_SECRET_KEY, esta con «openssl rand -base64 32»)" >&2; exit 1; }
  echo "== creando .env con secretos nuevos"
  # Se arma aparte y se renombra al final: si algo falla no queda un .env a medias, que al repetir se respetaría.
  trap 'rm -f .env.nuevo' EXIT
  cp deploy/.env.example .env.nuevo
  chmod 600 .env.nuevo
  python3 - .env.nuevo "$url" "$jigd_url" "$bind" "$port" <<'PY'
import os, re, secrets, base64, sys
path, url, jigd_url, bind, port = sys.argv[1:6]
s = open(path).read()
def put(k, v):
    global s
    s, n = re.subn(rf'^{k}=.*$', lambda m: f'{k}={v}', s, flags=re.M)
    assert n == 1, k
put('POSTGRES_PASSWORD', secrets.token_urlsafe(24))
put('S3_SECRET_KEY', secrets.token_urlsafe(24))
put('JIGHUB_SECRET_KEY', base64.b64encode(secrets.token_bytes(32)).decode())
put('JIGHUB_METRICS_TOKEN', secrets.token_urlsafe(24))
if url: put('JIGHUB_BASE_URL', url.rstrip('/'))
if jigd_url: put('JIGD_PUBLIC_URL', jigd_url.rstrip('/'))
# Lo que se dio en el entorno queda en .env: los demás guiones, sin él, tienen que ver la misma instalación.
for k, v in (('COMPOSE_PROJECT_NAME', ''), ('JIGHUB_BIND', bind), ('JIGHUB_PORT', port), ('JIGD_PORT', ''), ('S3_CONSOLE_PORT', '')):
    v = v or os.environ.get(k, '')
    if v: put(k, v)
open(path, 'w').write(s)
PY
  mv .env.nuevo .env
  echo "   .env listo (permisos 600). Guarda una copia fuera de este servidor: contiene JIGHUB_SECRET_KEY."
else
  echo "== .env ya existe: lo dejo como está"
fi
al_salir() { # código
  [ "$1" = 0 ] || echo "La instalación no terminó. Corrige lo de arriba y repite deploy/instalar.sh sin opciones (no toca el .env). Lo que ya arrancó sigue en marcha: «docker compose ps» y «docker compose logs»." >&2
}
trap 'al_salir $?' EXIT
exigir_forma_de_entrar

jigd_image="$(imagen jigd)"
if [[ "$jigd_image" == localhost/* ]] && ! docker_cmd image inspect "$jigd_image" >/dev/null 2>&1; then
  echo "== no hay imagen $jigd_image: la construyo desde el código de jig (unos minutos)"
  DOCKER_CLI="$DOCKER_CLI" deploy/construir-jigd.sh "$jigd_image"
fi

echo "== imágenes"
preparar_imagenes
echo "== arrancando todo"
dc up -d --no-build
esperar_listo 300

base="$(env_get JIGHUB_BASE_URL http://localhost:8080)"
echo
echo "jighub está en marcha."
usuarios="$(dc exec -T db psql -U jighub -d jighub -Atc 'select count(*) from users' 2>/dev/null || true)"
# Una IPv4, o una IPv6 entre corchetes: WebAuthn pide un nombre de dominio.
es_ip='^https?://([0-9]{1,3}(\.[0-9]{1,3}){3}|\[[0-9a-fA-F:.]+\])(:[0-9]+)?/?$'
if [[ "$base" =~ $es_ip ]] && [ "$usuarios" = 0 ]; then
  echo "La dirección es una IP, así que no hay passkeys. Crea al dueño: docker compose exec jighub /usr/local/bin/jighub admin crear-dueno <usuario>  y abre su enlace."
elif [[ "$base" =~ $es_ip ]]; then
  echo "Ya hay usuarios. La dirección es una IP, así que no hay passkeys: se entra con GitHub, SSO o un enlace (docker compose exec jighub /usr/local/bin/jighub admin enlace <usuario>)."
elif [ "$usuarios" = 0 ]; then
  # La primera cuenta pide un código que solo ve quien tiene el servidor.
  registro="$(dc exec -T jighub /usr/local/bin/jighub admin codigo-registro 2>/dev/null || true)"
  echo "Falta crear al dueño: abre  ${registro:-${base}/registro}  y registra tu passkey (eso cierra el registro)."
  [ -n "$registro" ] || echo "El código que pide esa página: docker compose exec jighub /usr/local/bin/jighub admin codigo-registro"
  echo "O créalo desde aquí: docker compose exec jighub /usr/local/bin/jighub admin crear-dueno <usuario>"
else
  echo "Ya hay usuarios: entra por  ${base}/entrar  (si perdiste la passkey: docker compose exec jighub /usr/local/bin/jighub admin enlace)."
fi
echo "Estado: ${base}/salud    Métricas: ${base}/metrics (con JIGHUB_METRICS_TOKEN)"
echo "Qué falta por configurar (correo, jig desde otras máquinas): docker compose exec jighub /usr/local/bin/jighub admin comprobar"
respaldos="$(env_get BACKUP_PATH backups)"
case "$respaldos" in
  backups) respaldos="el volumen «backups»" ;;
esac
echo "Respaldo diario a las $(env_get BACKUP_HORA 03:17) UTC en $respaldos."
