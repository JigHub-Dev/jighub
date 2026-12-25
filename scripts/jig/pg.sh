#!/usr/bin/env bash
# Se carga con source. Arranca el PostgreSQL desechable de pruebas (puerto 54329 si no se da otro) y da usar_base <nombre>.
# Es solo para pruebas: sin fsync (los datos no importan) y con conexiones de sobra para las partes a la vez.
export PATH="/opt/homebrew/opt/postgresql@17/bin:/usr/lib/postgresql/17/bin:$PATH" LC_ALL=en_US.UTF-8
CASA=${JIGHUB_PRUEBAS:-$HOME/.jighub-pruebas}
PUERTO_PG=${JIGHUB_PG_PUERTO:-54329}
PG=${JIGHUB_PG_CARPETA:-$CASA/pg}
mkdir -p "$CASA"
sql() { PGOPTIONS='-c client_min_messages=warning' psql -h 127.0.0.1 -p "$PUERTO_PG" -U postgres -d postgres -v ON_ERROR_STOP=1 -qAt -c "$1"; }

# Si la máquina se apaga sin parar PostgreSQL, recuperar el WAL de una batería tarda minutos. Como los datos no importan,
# un servidor que no contesta se tira y se crea de nuevo. El candado evita que dos pruebas lo hagan a la vez.
tirar_pg_caido() {
  pg_isready -q -h 127.0.0.1 -p "$PUERTO_PG" && return 0
  local pid
  pid=$(head -1 "$PG/postmaster.pid" 2>/dev/null)
  [[ -n $pid && $(cat "/proc/$pid/comm" 2>/dev/null) == postgres ]] && pg_ctl -D "$PG" -m immediate -w stop >/dev/null
  rm -rf "$PG"
}

arrancar_pg() {
  if [[ $(uname) == Linux ]]; then
    exec 8>"$PG.candado" && flock 8 && tirar_pg_caido || return 1
  fi
  if [[ ! -d $PG ]]; then
    initdb -D "$PG" -U postgres -A trust -E UTF8 >/dev/null || return 1
    cat >>"$PG/postgresql.conf" <<CONF
port = $PUERTO_PG
listen_addresses = '127.0.0.1'
unix_socket_directories = ''
max_connections = 500
max_locks_per_transaction = 512
shared_buffers = 512MB
fsync = off
synchronous_commit = off
full_page_writes = off
autovacuum = off
checkpoint_timeout = 1h
CONF
    # Sin lo que solo sirve para replicar y con pocos puntos de control.
    [[ $(uname) == Linux ]] && printf '%s\n' 'wal_level = minimal' 'max_wal_senders = 0' "max_wal_size = ${JIGHUB_PG_WAL:-8GB}" >>"$PG/postgresql.conf"
  fi
  # 8>&-: PostgreSQL no se queda con el candado.
  pg_ctl -D "$PG" status >/dev/null || pg_ctl -D "$PG" -l "$PG.log" -w start >/dev/null 8>&- || return 1
  # jighub no es superusuario: así la RLS se prueba de verdad. Con el candado: dos pruebas a la vez chocaban al crearlo.
  sql "DO \$\$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'jighub') THEN CREATE ROLE jighub LOGIN CREATEDB; END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'jighub_test_app') THEN
      CREATE ROLE jighub_test_app; GRANT jighub_test_app TO jighub;
    END IF;
  END \$\$"
  local estado=$?
  exec 8>&-
  return $estado
}

# usar_base <nombre>: deja JIGHUB_TEST_DATABASE_URL apuntando a esa base, creándola si falta.
usar_base() {
  local hay="SELECT 1 FROM pg_database WHERE datname = '$1'"
  # Si falla porque otra prueba la acaba de crear, vale igual.
  [[ -n $(sql "$hay") ]] || sql "CREATE DATABASE $1 OWNER jighub" || [[ -n $(sql "$hay") ]] || return 1
  export JIGHUB_TEST_DATABASE_URL="postgres://jighub@127.0.0.1:$PUERTO_PG/$1?sslmode=disable"
}
