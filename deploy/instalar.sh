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
    --url) url="$2"; shift 2 ;;
    --jigd-url) jigd_url="$2"; shift 2 ;;
    --bind) bind="$2"; shift 2 ;;
    --port) port="$2"; shift 2 ;;
    -h|--help) sed -n '2,6p' "$0"; exit 0 ;;
    *) echo "opción desconocida: $1" >&2; exit 2 ;;
  esac
done

if [ ! -f .env ]; then
  command -v python3 >/dev/null 2>&1 || { echo "falta python3, que hace falta para crear .env (o créalo a mano: copia deploy/.env.example a .env y rellena POSTGRES_PASSWORD, S3_SECRET_KEY, JIGHUB_METRICS_TOKEN y JIGHUB_SECRET_KEY, esta con «openssl rand -base64 32»)" >&2; exit 1; }
  echo "== creando .env con secretos nuevos"
  # Se arma aparte y se renombra al final: si algo falla no queda un .env a medias, que al repetir se respetaría.
  trap 'rm -f .env.nuevo' EXIT
  cp deploy/.env.example .env.nuevo
  chmod 600 .env.nuevo
  python3 - .env.nuevo "$url" "$jigd_url" "$bind" "$port" <<'PY'
import re, secrets, base64, sys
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
if bind: put('JIGHUB_BIND', bind)
if port: put('JIGHUB_PORT', port)
open(path, 'w').write(s)
PY
  mv .env.nuevo .env
  echo "   .env listo (permisos 600). Guarda una copia fuera de este servidor: contiene JIGHUB_SECRET_KEY."
else
  echo "== .env ya existe: lo dejo como está"
fi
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
  echo "Falta crear al dueño: abre  ${base}/registro  y registra tu passkey (eso cierra el registro)."
else
  echo "Ya hay usuarios: entra por  ${base}/entrar  (si perdiste la passkey: docker compose exec jighub /usr/local/bin/jighub admin enlace)."
fi
echo "Estado: ${base}/salud    Métricas: ${base}/metrics (con JIGHUB_METRICS_TOKEN)"
echo "Qué falta por configurar (correo, jig desde otras máquinas): docker compose exec jighub /usr/local/bin/jighub admin comprobar"
echo "Respaldo diario a las $(env_get BACKUP_HORA 03:17) UTC en el volumen «backups»."
