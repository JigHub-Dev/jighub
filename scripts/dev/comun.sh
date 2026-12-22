# Funciones comunes de los scripts de scripts/dev/. Se cargan con `. "$(dirname "$0")/comun.sh"`; no se ejecuta solo.
#
# Cada entorno de prueba se llama `nombre` y vive en <tmp>/jighub-prueba-<nombre>/ (tmp = /tmp, corto a propósito:
# el socket Unix de macOS admite 104 caracteres). Sin nombre se usa `s<puesto>` de la carpeta de jig (por ejemplo
# `s26`), o `prueba` fuera de una carpeta de jig: así dos sesiones distintas no pisan el entorno de la otra.

export PATH="$HOME/.jig/bin:$HOME/go/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH"

DEV_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RAIZ="$(cd "$DEV_DIR/../.." && pwd)"
PRUEBA_TMP="${JIGHUB_PRUEBA_TMP:-/tmp}"

# Nombre por omisión: s<puesto> si la raíz es una carpeta de jig, si no `prueba`.
nombre_por_defecto() {
	local slot=""
	if [[ -f "$RAIZ/.jig/env" ]]; then
		slot="$(sed -n 's/^JIG_SLOT=//p' "$RAIZ/.jig/env" | head -1)"
	fi
	if [[ -n "$slot" ]]; then echo "s$slot"; else echo "prueba"; fi
}

# Valida el nombre: minúsculas, números y guiones, para que sirva en rutas y en el nombre de la base.
nombre_valido() {
	[[ "$1" =~ ^[a-z0-9][a-z0-9-]{0,19}$ ]] || {
		echo "nombre inválido '$1': usa 1 a 20 letras minúsculas, números o guiones" >&2
		return 1
	}
}

dir_de() { echo "$PRUEBA_TMP/jighub-prueba-$1"; }

# Nombre de la base de PostgreSQL de ese entorno: jighub_<nombre> con guiones bajos.
base_de() { echo "jighub_${1//-/_}"; }

# vivo <archivo-pid>: verdadero si el archivo existe y su proceso sigue corriendo.
vivo() {
	local pid
	[[ -s "$1" ]] || return 1
	pid="$(cat "$1")"
	kill -0 "$pid" 2>/dev/null
}

# Pid del proceso del que cuelgan los procesos de prueba: si ese proceso muere, ellos se cierran solos.
# El padre directo de un script lanzado desde una herramienta o desde `zsh -c`/`bash -c` es un shell de un solo uso que
# muere al terminar la orden; en ese caso se sube hasta el primer ancestro que no es un `shell -c`.
# JIGHUB_PRUEBA_PID fija el pid a mano.
duenio_pid() {
	if [[ -n "${JIGHUB_PRUEBA_PID:-}" ]]; then echo "$JIGHUB_PRUEBA_PID"; return; fi
	local p="$PPID" cmd next
	while :; do
		cmd="$(ps -o command= -p "$p" 2>/dev/null || true)"
		case "$cmd" in
		*/zsh\ -c* | */bash\ -c* | */sh\ -c* | zsh\ -c* | bash\ -c* | sh\ -c*)
			next="$(ps -o ppid= -p "$p" | tr -d ' ')"
			[[ -n "$next" && "$next" -gt 1 ]] || break
			p="$next"
			;;
		*) break ;;
		esac
	done
	echo "$p"
}

# parar_pid <archivo-pid>: TERM, espera un poco y KILL si hace falta; borra el archivo.
parar_pid() {
	local f="$1" pid i
	[[ -s "$f" ]] || return 0
	pid="$(cat "$f")"
	if kill -0 "$pid" 2>/dev/null; then
		kill -TERM "$pid" 2>/dev/null || true
		for i in 1 2 3 4 5 6 7 8 9 10; do
			kill -0 "$pid" 2>/dev/null || break
			sleep 0.3
		done
		kill -0 "$pid" 2>/dev/null && kill -KILL "$pid" 2>/dev/null || true
	fi
	rm -f "$f"
}
