package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/testresults"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Lo que dice una prueba vino en el informe: sale escapado.
func TestPanelDePruebasEscapa(t *testing.T) {
	vm := &vbase.TestsVM{Counts: testresults.Counts{Tests: 1, Failed: 1}, More: 2, Rows: []vbase.TestRowV{{Result: testresults.Result{Case: testresults.Case{
		Name: "<img src=x>", Message: "<script>a()</script>", Detail: "</pre><b>", Path: "a/b.go", Line: 3}}, Href: "/o/p/archivo/a/b.go#L3"}}}
	var out strings.Builder
	if err := vbase.TestsPanel(vm).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, bad := range []string{"<img", "<script>", "</pre><b>"} {
		if strings.Contains(got, bad) {
			t.Errorf("sin escapar: %s", bad)
		}
	}
	for _, want := range []string{"a/b.go:3", "1 prueba:", "1 falla,", "2 pruebas más no salen"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %s", want, got)
		}
	}
}

// La pestaña Pruebas no desmiente al resumen: con fallos en un informe subido, lo dice y los enseña.
func TestPestanaDePruebasEnsenaLosInformes(t *testing.T) {
	vm := vbase.ChangeVM{Cov: &jigd.Coverage{}, Tests: &vbase.TestsVM{Counts: testresults.Counts{Tests: 2, Failed: 1}}}
	var out strings.Builder
	if err := vcodigo.TestsTab(vm).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Los informes subidos sí traen fallos", "2 pruebas: 1 pasa, 1 falla,"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %s", want, got)
		}
	}
}

// Las partes de un archivo grande se dicen de una pieza, sin espacio antes de los dos puntos.
func TestEtiquetaDeParte(t *testing.T) {
	for want, p := range map[string]vbase.PartsVM{
		"Parte 1 de 5: líneas 1 a 12\u00a0000.":            {N: 1, Count: 5, From: 1, To: 12000},
		"Parte 2 de 5: cae dentro de una línea muy larga.": {N: 2, Count: 5},
	} {
		if got := p.Label(context.Background()); got != want {
			t.Errorf("%q, se esperaba %q", got, want)
		}
	}
}

func TestSeccionDePruebasDelProyecto(t *testing.T) {
	vm := &vbase.ProjectTestsVM{Tx: 4, Unstable: []testresults.Flaky{{Name: "a<b", Contents: 2, LastTx: 4}},
		Slow: []testresults.Result{{Case: testresults.Case{Name: "lenta", Millis: 1500}}}}
	var out strings.Builder
	if err := vbase.ProjectTestsSection("/o/p", vm).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"a&lt;b", "1.5s", "/o/p/cambio/4"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %s", want, got)
		}
	}
}
