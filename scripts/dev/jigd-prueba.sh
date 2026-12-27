#!/usr/bin/env bash
# jigd-prueba.sh [nombre]: arranca un jigd de prueba con hogar propio y le carga el proyecto `muestra` con historia real.
#
# No toca el jigd real (~/.jig). Todo vive en /tmp/jighub-prueba-<nombre>/ (ver comun.sh para el nombre por omisión):
#   home/  hogar de jigd (socket home/jigd.sock)      work/  carpetas de trabajo de jig     fuente/  árbol importado
#   jigd.pid, jigd.log                                entorno.sh  variables para usar `jig` contra este jigd
# jigd se cierra solo si muere el proceso que lo lanzó (JIG_DIE_WITH_PID; ver duenio_pid en comun.sh).
# Es idempotente: si ya corre con la historia completa, solo vuelve a imprimir los datos; si quedó a medias o
# parado, lo rehace desde cero. Parar: scripts/dev/parar-prueba.sh <nombre>.
set -euo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/comun.sh"

NOMBRE="${1:-$(nombre_por_defecto)}"
nombre_valido "$NOMBRE"
D="$(dir_de "$NOMBRE")"
MUESTRA="$DEV_DIR/muestra"

command -v jigd >/dev/null || { echo "no encuentro jigd en el PATH (~/.jig/bin)" >&2; exit 1; }
command -v jig >/dev/null || { echo "no encuentro jig en el PATH (~/.jig/bin)" >&2; exit 1; }
command -v python3 >/dev/null || { echo "hace falta python3" >&2; exit 1; }

# Dentro de una carpeta de jig, `jig` habla con el servidor de esa carpeta y no admite otro hogar: se trabaja desde fuera.
cd "$PRUEBA_TMP"

# Todas las llamadas a jig de este script hablan con el jigd de prueba y no lanzan otro por su cuenta.
export JIG_HOME="$D/home" JIG_NO_AUTOSTART=1
unset JIG_WORK || true

contar_cambios() { jig log --project muestra 2>/dev/null | grep -c '^@[0-9]' || true; }

informe() {
	echo "jigd de prueba '$NOMBRE' listo con $(contar_cambios) cambios en el proyecto muestra"
	echo "  socket: $D/home/jigd.sock"
	echo "  hogar:  $D/home   (carpetas de trabajo en $D/work)"
	echo "  pid:    $(cat "$D/jigd.pid")   (archivo $D/jigd.pid; se cierra solo si muere el pid $(cat "$D/duenio.pid"))"
	echo "  usar jig contra él (fuera de una carpeta de jig):  . $D/entorno.sh && jig log --project muestra"
	echo "  parar:  $DEV_DIR/parar-prueba.sh $NOMBRE"
}

if vivo "$D/jigd.pid" && [[ -S "$D/home/jigd.sock" && -f "$D/historia-completa" && -f "$D/home/jigd.toml" ]]; then
	informe
	exit 0
fi

# ---- Rehacer desde cero ----------------------------------------------------------------------------------------
parar_pid "$D/jigd.pid"
case "$D" in "$PRUEBA_TMP"/jighub-prueba-*) rm -rf "$D" ;; *) echo "ruta inesperada: $D" >&2; exit 1 ;; esac
mkdir -p "$D/home" "$D/work" "$D/fuente"
# Unir una propuesta declara el autor de un cambio ajeno (`act_as`): jigd lo admite a quien entra por el socket y está aquí.
printf '[delegates]\nallow = ["%s"]\n' "$(id -un)" >"$D/home/jigd.toml"

# ---- Árbol de la muestra: lo escrito a mano más lo generado -----------------------------------------------------
cp -R "$MUESTRA/." "$D/fuente/"

generar_muestra() {
	local f="$D/fuente"
	mkdir -p "$f/internal/catalogo" "$f/datos/lotes" "$f/bin"
	# Archivo largo de código (unas 3000 líneas).
	awk 'BEGIN {
		print "// Código generado por scripts/dev/jigd-prueba.sh. No editar a mano."
		print "package catalogo"
		print ""
		print "// Item es una pieza del catálogo; el precio va en céntimos."
		print "type Item struct {"
		print "\tID       int"
		print "\tNombre   string"
		print "\tCentimos int"
		print "}"
		print ""
		print "// Items trae el catálogo completo."
		print "var Items = []Item{"
		for (i = 1; i <= 2985; i++) printf "\t{%d, \"pieza-%04d\", %d},\n", i, i, (i * 37) % 900 + 100
		print "}"
		print ""
		print "// Buscar devuelve la pieza con ese id."
		print "func Buscar(id int) (Item, bool) {"
		print "\tif id < 1 || id > len(Items) {"
		print "\t\treturn Item{}, false"
		print "\t}"
		print "\treturn Items[id-1], true"
		print "}"
	}' >"$f/internal/catalogo/catalogo_gen.go"
	# Archivo grande (más de 1,2 MB) de líneas JSON.
	awk 'BEGIN {
		split("norte sur este oeste", reg, " ")
		split("venta devolucion ajuste", tipo, " ")
		for (i = 1; i <= 9300; i++)
			printf "{\"id\":%d,\"t\":\"2026-%02d-%02dT%02d:%02d:00Z\",\"tipo\":\"%s\",\"region\":\"%s\",\"detalle\":\"registro de ejemplo %06d para probar archivos grandes\"}\n", \
				i, 1 + i % 12, 1 + i % 28, i % 24, i % 60, tipo[1 + i % 3], reg[1 + i % 4], i * 7
	}' >"$f/datos/eventos.jsonl"
	# Una carpeta con 40 archivos.
	local n
	for n in $(seq -w 1 40); do
		printf 'lote %s\nestado: recibido\nunidades: %d\n' "$n" $((10#$n * 13 % 97 + 5)) >"$f/datos/lotes/lote-$n.txt"
	done
	# Binario pequeño con bytes que no son texto.
	perl -e 'print pack("C*", map { ($_ * 37 + 11) % 256 } 0 .. 2047)' >"$f/bin/sonda.bin"
}
generar_muestra

# ---- Arrancar jigd ----------------------------------------------------------------------------------------------
DUENIO="$(duenio_pid)"
echo "$DUENIO" >"$D/duenio.pid"
(
	cd "$D"
	env -i PATH="$PATH" HOME="$HOME" LANG="${LANG:-en_US.UTF-8}" TMPDIR="${TMPDIR:-/tmp}" \
		JIG_HOME="$D/home" JIG_DIE_WITH_PID="$DUENIO" \
		nohup "$(command -v jigd)" --home "$D/home" --work "$D/work" >"$D/jigd.log" 2>&1 </dev/null &
	echo $! >"$D/jigd.pid"
)
for _ in $(seq 1 100); do
	[[ -S "$D/home/jigd.sock" ]] && break
	sleep 0.2
done
[[ -S "$D/home/jigd.sock" ]] || { echo "jigd no arrancó; mira $D/jigd.log" >&2; exit 1; }

cat >"$D/entorno.sh" <<EOF
# Source este archivo para que \`jig\` hable con el jigd de prueba '$NOMBRE' y no con ~/.jig.
export JIG_HOME="$D/home" JIG_NO_AUTOSTART=1
EOF

JIG_AGENT=importador jig import "$D/fuente" --project muestra | head -1

# ---- Historia ---------------------------------------------------------------------------------------------------
# Edición con comprobación: falla si el texto buscado no aparece exactamente una vez.
reemplazar() {
	python3 - "$1" "$2" "$3" <<'PY'
import sys
ruta, viejo, nuevo = sys.argv[1:4]
s = open(ruta, encoding="utf-8").read()
assert s.count(viejo) == 1, f"{ruta}: {viejo!r} aparece {s.count(viejo)} veces"
open(ruta, "w", encoding="utf-8").write(s.replace(viejo, nuevo))
PY
}

# cambio <agente> <tarea> <función-del-paso> <motivo> [opciones de land...]
# Pide carpeta, corre el paso dentro de ella, entra el cambio y libera la carpeta. La nota larga, si hay, va en $NOTA.
cambio() {
	local agente="$1" tarea="$2" paso="$3" motivo="$4" salida carpeta
	shift 4
	salida="$(JIG_AGENT="$agente" jig start "$tarea" --project muestra)"
	carpeta="${salida%%$'\n'*}"
	[[ -d "$carpeta" ]] || { echo "jig start no dio carpeta: $salida" >&2; exit 1; }
	(
		cd "$carpeta"
		export JIG_AGENT="$agente"
		"$paso"
		if [[ -n "${NOTA:-}" ]]; then
			printf '%s\n' "$NOTA" | jig land "$motivo" --notes - "$@" | head -1
		else
			jig land "$motivo" "$@" | head -1
		fi
	)
	(cd "$carpeta" && JIG_AGENT="$agente" jig release >/dev/null)
	NOTA=""
}

paso_coma() {
	reemplazar internal/calc/calc.go "case unicode.IsDigit(r) || r == '.':" "case unicode.IsDigit(r) || r == '.' || r == ',':"
	reemplazar internal/calc/calc.go "(unicode.IsDigit(runas[j]) || runas[j] == '.')" "(unicode.IsDigit(runas[j]) || runas[j] == '.' || runas[j] == ',')"
	reemplazar internal/calc/calc.go 'return strconv.ParseFloat(t.Valor, 64)' 'return strconv.ParseFloat(strings.ReplaceAll(t.Valor, ",", "."), 64)'
}
paso_vaciar() {
	cat >>internal/almacen/almacen.go <<'GO'

// Vaciar descarta todas las operaciones guardadas.
func (h *Historial) Vaciar() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = nil
}
GO
}
paso_readme_instalar() {
	reemplazar README.md '## Uso
' '## Requisitos

Go 1.21 o posterior y Python 3.9 o posterior. No hay dependencias externas.

## Uso
'
	reemplazar docs/guia.md '## Errores' '## Atajos de la interfaz

- `Enter` evalúa la expresión.
- `Escape` limpia el campo.

## Errores'
}
paso_prueba_negativos() {
	cat >>internal/calc/calc_test.go <<'GO'

func TestNegativosAnidados(t *testing.T) {
	got, err := Evaluar("-(2 + 3) * -2")
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	if got != 10 {
		t.Fatalf("quería 10, llegó %v", got)
	}
}
GO
}
paso_escape() {
	reemplazar web/app.js 'export { evaluar, pintar };' 'entrada?.addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") {
    entrada.value = "";
    entrada.setCustomValidity("");
  }
});

export { evaluar, pintar };'
}
paso_renombrar_resumen() {
	mv scripts/resumen.py scripts/resumen_ventas.py
	reemplazar scripts/resumen_ventas.py '"""Resume datos/ventas.csv: total por región y producto más vendido."""' '"""Resume datos/ventas.csv: total por región, producto más vendido y ticket medio."""'
	reemplazar scripts/resumen_ventas.py '    print(f"\nMayor venta: {mejor.producto} en {mejor.region} ({mejor.total:.2f})")' '    print(f"\nMayor venta: {mejor.producto} en {mejor.region} ({mejor.total:.2f})")
    print(f"Ticket medio: {sum(v.total for v in ventas) / len(ventas):.2f}")'
	reemplazar Makefile 'python3 scripts/resumen.py datos/ventas.csv' 'python3 scripts/resumen_ventas.py datos/ventas.csv'
	reemplazar README.md 'python3 scripts/resumen.py datos/ventas.csv' 'python3 scripts/resumen_ventas.py datos/ventas.csv'
	reemplazar README.md '[`scripts`](scripts/resumen.py)' '[`scripts`](scripts/resumen_ventas.py)'
}
paso_borrar_arquitectura() {
	cat >>docs/guia.md <<'MD'

## Piezas

`calc` convierte el texto en fichas y las evalúa por descenso recursivo; `almacen` guarda las últimas operaciones;
`cmd/muestra` une las dos y habla con la terminal.
MD
	rm docs/arquitectura.md
	reemplazar README.md 'Más detalle en la [guía](docs/guia.md) y en la [arquitectura](docs/arquitectura.md).' 'Más detalle en la [guía](docs/guia.md).'
}
paso_recrear_arquitectura() {
	cat >docs/arquitectura.md <<'MD'
# Arquitectura

La calculadora separa el análisis del almacenamiento para poder probar cada pieza sola.

## Paquetes

| Paquete | Responsabilidad |
| --- | --- |
| `internal/calc` | Fichas, descenso recursivo y errores de sintaxis. |
| `internal/almacen` | Historial en memoria con límite y acceso concurrente. |
| `cmd/muestra` | Lectura de argumentos o entrada estándar y salida por terminal. |

## Decisiones

- Los números son `float64`: alcanza para una calculadora de escritorio.
- El historial no se guarda en disco; ver `datos/config.json`.
- Los errores de sintaxis dicen la posición del carácter inesperado.

Para el uso diario, la [guía](guia.md).
MD
	reemplazar README.md 'Más detalle en la [guía](docs/guia.md).' 'Más detalle en la [guía](docs/guia.md) y en la [arquitectura](docs/arquitectura.md).'
}
paso_pila_ver() {
	reemplazar src/pila.rs '    pub fn len(&self) -> usize {' '    pub fn ver(&self) -> Option<&T> {
        self.items.last()
    }

    pub fn len(&self) -> usize {'
	reemplazar src/pila.rs '        assert_eq!(p.apilar(2), Err(ErrorPila::Llena));
    }' '        assert_eq!(p.apilar(2), Err(ErrorPila::Llena));
    }

    #[test]
    fn ver_no_saca_el_valor() {
        let mut p = Pila::nueva(2);
        p.apilar(7).unwrap();
        assert_eq!(p.ver(), Some(&7));
        assert_eq!(p.len(), 1);
    }'
}
paso_catalogo_precios() {
	# Cambia el precio de una de cada 250 piezas: así el archivo largo queda con autoría repartida.
	python3 - <<'PY'
import re
ruta = "internal/catalogo/catalogo_gen.go"
lineas = open(ruta, encoding="utf-8").read().split("\n")
cambiadas = 0
for i, l in enumerate(lineas):
    m = re.match(r'^\t\{(\d+), "(pieza-\d+)", (\d+)\},$', l)
    if m and int(m.group(1)) % 250 == 0:
        lineas[i] = f'\t{{{m.group(1)}, "{m.group(2)}", {int(m.group(3)) + 50}}},'
        cambiadas += 1
assert cambiadas == 11, cambiadas
open(ruta, "w", encoding="utf-8").write("\n".join(lineas))
PY
}
paso_prueba_almacen() {
	cat >internal/almacen/almacen_test.go <<'GO'
package almacen

import "testing"

func TestLimite(t *testing.T) {
	h := Nuevo(2)
	h.Agregar("1 + 1", 2)
	h.Agregar("2 + 2", 4)
	h.Agregar("3 + 3", 6)
	got := h.Ultimas()
	if len(got) != 2 || got[0].Expresion != "3 + 3" {
		t.Fatalf("historial inesperado: %+v", got)
	}
}

func TestVaciar(t *testing.T) {
	h := Nuevo(5)
	h.Agregar("1 + 1", 2)
	h.Vaciar()
	if n := len(h.Ultimas()); n != 0 {
		t.Fatalf("quedaron %d operaciones", n)
	}
}

func TestPorResultado(t *testing.T) {
	h := Nuevo(5)
	h.Agregar("9 - 1", 8)
	h.Agregar("1 + 1", 2)
	if got := h.PorResultado(); got[0].Resultado != 2 {
		t.Fatalf("no está ordenado: %+v", got)
	}
}
GO
}
paso_mover_tipos() {
	mkdir -p web/tipos
	mv web/tipos.ts web/tipos/historial.ts
	reemplazar web/tipos/historial.ts 'export type Estado = "pendiente" | "correcta" | "fallida";' 'export type Estado = "pendiente" | "correcta" | "fallida" | "cancelada";'
	reemplazar README.md '[tipos en TypeScript](web/tipos.ts)' '[tipos en TypeScript](web/tipos/historial.ts)'
}
paso_hash_nulo() {
	reemplazar src/hash.c 'uint32_t fnv1a(const char *texto) {
    uint32_t h = FNV_OFFSET;' 'uint32_t fnv1a(const char *texto) {
    if (texto == NULL) {
        return 0;
    }
    uint32_t h = FNV_OFFSET;'
	reemplazar datos/config.json '"version": "0.3.0"' '"version": "0.4.0"'
	printf '2026-11-30,sur,perno,310,0.35\n2026-12-02,este,clavo,95,0.03\n' >>datos/ventas.csv
}
paso_lotes() {
	local n
	for n in 03 17 29; do
		reemplazar "datos/lotes/lote-$n.txt" 'estado: recibido' 'estado: revisado'
	done
	rm datos/lotes/lote-40.txt
}
paso_notebook() {
	reemplazar notebooks/analisis.ipynb 'Falta comparar contra el trimestre anterior.' 'Falta comparar contra el trimestre anterior y separar devoluciones de ventas.'
}

cambio ana "Aceptar coma decimal" paso_coma "Aceptar la coma como separador decimal en las expresiones"
cambio luis "Vaciar historial" paso_vaciar "Agregar Historial.Vaciar para limpiar el almacén en memoria"
cambio agente-docs "README: requisitos y atajos" paso_readme_instalar "Documentar requisitos del proyecto y atajos de teclado de la interfaz"
cambio agente-pruebas "Prueba de negativos" paso_prueba_negativos "Cubrir negativos anidados en el analizador, que no tenían prueba" --relates @2
cambio marta "Escape limpia el campo" paso_escape "El campo de expresión se limpia con Escape, como dice la guía"
cambio ana "Renombrar resumen" paso_renombrar_resumen "Renombrar resumen.py a resumen_ventas.py y añadir el ticket medio"
cambio luis "Fundir arquitectura en la guía" paso_borrar_arquitectura "Borrar docs/arquitectura.md: su contenido cabe en la guía"
cambio agente-docs "Volver a separar arquitectura" paso_recrear_arquitectura "Recrear docs/arquitectura.md con las decisiones de diseño, que la guía no debe cargar" --follows @8
cambio marta "Pila: ver sin sacar" paso_pila_ver "Agregar Pila::ver para mirar la cima sin desapilar"
cambio luis "Precios del catálogo" paso_catalogo_precios "Subir 50 céntimos las piezas múltiplo de 250 tras la revisión de proveedores"
cambio agente-pruebas "Pruebas del almacén" paso_prueba_almacen "Probar el límite, Vaciar y el orden por resultado del almacén" --relates @3
cambio ana "Mover tipos de TypeScript" paso_mover_tipos "Mover tipos.ts a web/tipos/historial.ts y admitir el estado cancelada"
NOTA=$'Contexto: el hash devolvía basura si se llamaba con NULL desde el binario de sondas.\nSe devuelve 0 como pidió luis; no cambia el hash de cadenas válidas.\nTambién se sube la versión a 0.4.0 y se anotan dos ventas de diciembre.' \
	cambio marta "Hash seguro con NULL" paso_hash_nulo "fnv1a acepta NULL; versión 0.4.0 y ventas de diciembre" --relates @6
cambio luis "Revisar lotes" paso_lotes "Marcar tres lotes como revisados y quitar el lote 40, duplicado del 39"
cambio agente-docs "Notebook: siguiente paso" paso_notebook "Anotar en el cuaderno que faltan las devoluciones"

# Una revisión de otra persona sobre un cambio, para que haya notas en la ficha.
JIG_AGENT=luis jig note @2 "Se prueba con el caso 1,5 + 2,5" --kind review-ok --project muestra >/dev/null
# Solo se escribe si todo lo anterior salió: sin esta marca, la próxima vez se rehace.
: >"$D/historia-completa"

informe
