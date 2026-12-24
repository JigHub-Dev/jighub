#!/usr/bin/env bash
# servidor-prueba.sh <puerto> [nombre]: compila y arranca jighub contra el jigd de prueba y una base propia.
#
# - Base: jighub_<nombre> en el PostgreSQL local (rol jighub, contraseña jighub_dev, como `make db`); se crea si falta.
# - jigd: el de scripts/dev/jigd-prueba.sh con el mismo nombre (lo arranca si no corre). Nunca el de ~/.jig.
# - Dirección: http://<nombre>.localhost:<puerto>. jighub escucha en 127.0.0.1, pero la base URL no puede ser una IP (las
#   passkeys de WebAuthn exigen un dominio) ni `localhost` a secas (las cookies no distinguen puertos y se pisarían con
#   las de otras sesiones): `<nombre>.localhost` da una cookie propia por entorno y resuelve a loopback sin tocar /etc/hosts.
# - Siembra el usuario dueño `dev` con una sesión y deja el token en <tmp>/jighub-prueba-<nombre>/sesion.token.
# - Se cierra solo si muere el proceso que lo lanzó (ver duenio_pid en comun.sh). Parar: scripts/dev/parar-prueba.sh.
# Es idempotente: repetirlo reinicia jighub (recompila) y emite una sesión nueva.
set -euo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/comun.sh"

[[ $# -ge 1 && "$1" =~ ^[0-9]+$ ]] || { echo "uso: servidor-prueba.sh <puerto> [nombre]" >&2; exit 2; }
PUERTO="$1"
NOMBRE="${2:-$(nombre_por_defecto)}"
nombre_valido "$NOMBRE"
D="$(dir_de "$NOMBRE")"
BD="$(base_de "$NOMBRE")"
ORG="equipo"
URL="http://$NOMBRE.localhost:$PUERTO"
PSQL_ADMIN=(psql -h 127.0.0.1 -d postgres -v ON_ERROR_STOP=1 -qtA)

# Reinicio: si jighub de este nombre ya corría, se para primero (antes que jigd-prueba.sh, que puede rehacer el directorio y
# con él el pid).
parar_pid "$D/jighub.pid"
parar_pid "$D/vigilante.pid"

# jigd de prueba con la muestra. El dueño se calcula aquí: desde jigd-prueba.sh sería este mismo script, que termina al
# acabar de arrancar y se llevaría al jigd con él.
JIGHUB_PRUEBA_PID="$(duenio_pid)" bash "$DEV_DIR/jigd-prueba.sh" "$NOMBRE" >"$D.jigd.salida" 2>&1 || { cat "$D.jigd.salida" >&2; exit 1; }
rm -f "$D.jigd.salida"
vivo "$D/jigd.pid" || { echo "el jigd de prueba no está corriendo" >&2; exit 1; }

if lsof -nP -iTCP:"$PUERTO" -sTCP:LISTEN >/dev/null 2>&1; then
	echo "el puerto $PUERTO ya está en uso por otro proceso: elige otro" >&2
	exit 1
fi

# Base de datos.
[[ "$("${PSQL_ADMIN[@]}" -c "select 1 from pg_roles where rolname='jighub'")" == 1 ]] ||
	"${PSQL_ADMIN[@]}" -c "create role jighub login password 'jighub_dev'"
[[ "$("${PSQL_ADMIN[@]}" -c "select 1 from pg_database where datname='$BD'")" == 1 ]] ||
	"${PSQL_ADMIN[@]}" -c "create database $BD owner jighub"

# Binario en el directorio temporal del entorno.
mkdir -p "$D/bin" "$D/data"
# JIGHUB_PRUEBA_OVERLAY (opcional): fichero de `go build -overlay` para sustituir piezas solo en este binario de prueba
# (lo usa scripts/dev/keycloak/ para el DNS de los dominios).
bash "$RAIZ/scripts/generar.sh"
(cd "$RAIZ" && GOFLAGS=-trimpath go build -p 3 ${JIGHUB_PRUEBA_OVERLAY:+-overlay "$JIGHUB_PRUEBA_OVERLAY"} -o "$D/bin/jighub" ./cmd/jighub)

# Arranque.
DUENIO="$(duenio_pid)"
(
	cd "$D"
	env -i PATH="$PATH" HOME="$HOME" LANG="${LANG:-en_US.UTF-8}" TMPDIR="${TMPDIR:-/tmp}" \
		JIGHUB_DATABASE_URL="postgres://jighub:jighub_dev@127.0.0.1:5432/$BD?sslmode=disable" \
		JIGHUB_ADDR="127.0.0.1:$PUERTO" JIGHUB_BASE_URL="$URL" JIGHUB_DATA_DIR="$D/data" JIGHUB_DEV=1 \
		JIGHUB_DB_MAX_CONNS="${JIGHUB_DB_MAX_CONNS:-5}" \
		${JIGHUB_OWNER_STORAGE_MB:+"JIGHUB_OWNER_STORAGE_MB=$JIGHUB_OWNER_STORAGE_MB"} \
		${GOMEMLIMIT:+"GOMEMLIMIT=$GOMEMLIMIT"} ${GOMAXPROCS:+"GOMAXPROCS=$GOMAXPROCS"} \
		JIGHUB_ORG_SLUG="$ORG" JIGHUB_JIGD_SOCKET="$D/home/jigd.sock" JIGHUB_POLL_EVERY=2s \
		nohup "$D/bin/jighub" >"$D/jighub.log" 2>&1 </dev/null &
	echo $! >"$D/jighub.pid"
	# Vigilante: si muere el proceso dueño, jighub se cierra (jigd ya lo hace por su cuenta).
	nohup bash -c 'while kill -0 "$1" 2>/dev/null; do sleep 5; done; kill -TERM "$2" 2>/dev/null' _ "$DUENIO" "$(cat "$D/jighub.pid")" \
		>/dev/null 2>&1 </dev/null &
	echo $! >"$D/vigilante.pid"
)

for _ in $(seq 1 150); do
	curl -fsS "$URL/salud" >/dev/null 2>&1 && break
	vivo "$D/jighub.pid" || { echo "jighub se cerró al arrancar; mira $D/jighub.log" >&2; tail -20 "$D/jighub.log" >&2; exit 1; }
	sleep 0.4
done
curl -fsS "$URL/salud" >/dev/null 2>&1 || { echo "jighub no respondió en /salud; mira $D/jighub.log" >&2; exit 1; }

# Siembra: dueño `dev` y una sesión nueva. La cookie lleva el token; la base guarda solo su SHA-256.
TOKEN="$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')"
(umask 077 && printf '%s\n' "$TOKEN" >"$D/sesion.token")
for _ in $(seq 1 50); do
	[[ "$("${PSQL_ADMIN[@]}" -d "$BD" -c "select 1 from organizations where slug='$ORG'")" == 1 ]] && break
	sleep 0.2
done
psql -h 127.0.0.1 -d "$BD" -v ON_ERROR_STOP=1 -q -v tok="$TOKEN" -v org="$ORG" <<'SQL' >/dev/null
insert into users (handle, display_name, is_instance_admin) values ('dev', 'Dev de prueba', true)
    on conflict (handle) do update set is_instance_admin = true;
insert into org_members (org_id, user_id, role)
    select o.id, u.id, 'owner' from organizations o, users u where o.slug = :'org' and u.handle = 'dev'
    on conflict (org_id, user_id) do update set role = 'owner';
insert into sessions (token_hash, user_id, expires_at, user_agent, confirmed_at, confirmed_method)
    select sha256(convert_to(:'tok', 'UTF8')), id, now() + interval '30 days', 'servidor-prueba', now(), 'recuperacion' from users where handle = 'dev';
SQL

# jighub registra como proyectos los que conoce jigd: se espera a `muestra` (hasta 30 s).
for _ in $(seq 1 100); do
	[[ "$("${PSQL_ADMIN[@]}" -d "$BD" -c "select 1 from projects where slug='muestra'")" == 1 ]] && break
	sleep 0.3
done

cat >"$D/servidor.env" <<EOF
URL=$URL
PUERTO=$PUERTO
BASE=$BD
EOF

echo "jighub de prueba '$NOMBRE' en $URL (pid $(cat "$D/jighub.pid"), registro $D/jighub.log)"
echo "  base: $BD   jigd: $D/home/jigd.sock   datos: $D/data"
echo "  proyecto: $URL/$ORG/muestra/"
echo "  token de sesión: $D/sesion.token"
echo "  para entrar en el navegador de la app, abre $URL/ y ejecuta en la consola:"
echo "    document.cookie='jighub_sesion=$TOKEN; path=/'"
echo "  con curl:  curl -b \"jighub_sesion=\$(cat $D/sesion.token)\" $URL/$ORG/muestra/"
echo "  parar:  $DEV_DIR/parar-prueba.sh $NOMBRE"
