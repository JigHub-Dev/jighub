package terminal

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// Lo que tiene señales va delante, y la salida no deja pasar saltos de línea de una ruta ajena.
func TestResumenDeRevisionEnLaTerminal(t *testing.T) {
	var out bytes.Buffer
	p := &peticion{out: &out}
	p.pintarResumenRevision("@3", resumenRevision{FilesTotal: 2, Added: 3, Risks: map[string]int{"zone": 1},
		Files: []archivoResumen{
			{Path: "a.go", Op: "modify", Added: 1},
			{Path: "pago/b.go\nfalso", Op: "add", Added: 2, Risks: []string{"zone"}, Zones: []string{"pagos"}},
		}})
	got := out.String()
	if !strings.HasPrefix(got, "@3: 2 archivo(s), +3 -0. Señales (archivos): zona protegida 1.") {
		t.Errorf("cabecera: %s", got)
	}
	if strings.Index(got, "pago/b.go falso") < 0 || strings.Index(got, "pago/b.go falso") > strings.Index(got, "a.go") {
		t.Errorf("orden: %s", got)
	}
	if !strings.Contains(got, "[zona protegida pagos]") {
		t.Errorf("zona: %s", got)
	}
}

func TestResumenDeRevisionEstaEnLaTabla(t *testing.T) {
	for _, ruta := range []string{"cambio resumen", "propuesta resumen"} {
		if _, ok := buscarOrden(ordenes(), ruta); !ok {
			t.Errorf("falta %q", ruta)
		}
	}
}

func TestResumenDeUnaComparacionDeProyectos(t *testing.T) {
	var out bytes.Buffer
	p := &peticion{out: &out}
	p.pintarResumenRevision("o/copia contra su original", resumenRevision{FilesTotal: 1, Truncated: []string{"faltan líneas\npor contar"},
		Files: []archivoResumen{{Path: "a.go", Op: "modify"}}})
	if got := out.String(); !strings.Contains(got, "Recortado: faltan líneas por contar") {
		t.Errorf("lo recortado: %s", got)
	}
	o, ok := buscarOrden(ordenes(), "proyecto comparar")
	if !ok || !slices.Contains(o.marcas, "resumen") {
		t.Errorf("proyecto comparar sin --resumen: %v %v", ok, o.marcas)
	}
}
