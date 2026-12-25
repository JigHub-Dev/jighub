# Se carga desde los scripts de scripts/jig/. jig corre sus comandos con un entorno casi vacío: todo va explícito.
# Lo que cambie de una máquina a otra va por variable de entorno (entre corchetes, el valor por defecto):
#   JIGHUB_TEST_DATABASE_URL [postgres://jighub:jighub_dev@127.0.0.1:5432/jighub_test?sslmode=disable]
JIG_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
export PATH="$HOME/go/bin:/usr/local/go/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH"
# Con las herramientas en otra carpeta, van en JIGHUB_PATH y pasan delante.
[[ -z ${JIGHUB_PATH:-} ]] || export PATH="$JIGHUB_PATH:$PATH"
# JIGHUB_GOFLAGS añade banderas de go (p. ej. compilar de uno en uno los paquetes de varios GB).
export GOFLAGS="-trimpath${JIGHUB_GOFLAGS:+ $JIGHUB_GOFLAGS}" CI=1
# El jigd y el jig con que se prueba contra un jigd real, si quien llama no los ha puesto ya (JIGHUB_E2E_JIGD y
# JIGHUB_E2E_JIG): los de la carpeta JIGHUB_JIG_DIR o, sin ella, los de la versión de scripts/jig/JIG_VERSION
# (jig-bin.sh). Si no están y este árbol no sabe compilarlos, las pruebas usan los de ~/.jig/bin o se saltan.
usar_jig_fijado() {
  [[ -n ${JIGHUB_E2E_JIGD:-} ]] && return 0
  local dir=${JIGHUB_JIG_DIR:-} plat=macos-arm64
  if [[ -n $dir ]]; then
    [[ -x $dir/jigd && -x $dir/jig ]] || { echo "JIGHUB_JIG_DIR no tiene jig y jigd: $dir" >&2; return 1; }
  else
    [[ $(uname) != Linux ]] || plat=linux-x86_64
    if ! dir=$(bash "$JIG_ROOT/scripts/jig/jig-bin.sh" "$plat"); then
      [[ ! -f $JIG_ROOT/deploy/jig/release-build.sh ]] || return 1
      echo "sin el jig de scripts/jig/JIG_VERSION: ponlo con JIGHUB_JIG_DIR; sigo con lo que haya en ~/.jig/bin" >&2
      return 0
    fi
  fi
  export JIGHUB_E2E_JIGD=$dir/jigd JIGHUB_E2E_JIG=$dir/jig
}
# Reparto de la carga. En Linux, 8 hilos; en macOS, que suele usarse para más cosas, 3 y con prioridad baja.
#   HILOS: GOMAXPROCS de cada proceso.  PAQUETES: -p de go test. La batería reparte por su cuenta (bateria.py; JIGHUB_PARTES).
if [[ $(uname) == Linux ]]; then
  HILOS=${JIGHUB_HILOS:-8} PAQUETES=${JIGHUB_PAQUETES:-8}
  suave() { "$@"; }
else
  HILOS=3 PAQUETES=3
  suave() { nice -n 10 "$@"; }
fi
# Lo generado a partir de las fuentes (scripts/generar.sh): no cuenta en la huella del árbol.
SIN_GENERADOS=(--exclude node_modules --exclude .jig --exclude /tmp --exclude '*_templ.go' --exclude /internal/web/static/dist
  --exclude /internal/md/temml --exclude '/internal/store/*.sql.go' --exclude /internal/store/db.go --exclude /internal/store/models.go
  --exclude /internal/store/querier.go)
export JIGHUB_TEST_DATABASE_URL="${JIGHUB_TEST_DATABASE_URL:-postgres://jighub:jighub_dev@127.0.0.1:5432/jighub_test?sslmode=disable}"
