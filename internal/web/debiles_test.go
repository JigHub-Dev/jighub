package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/debilitadas"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Cada aviso enlaza a donde se ve: la línea de la prueba en ese @N, o el cambio si ya no está. El nombre de la prueba es
// texto del código y sale escapado.
func TestAvisoDePruebasDebilitadas(t *testing.T) {
	ref := vbase.ProjectRef{Org: store.Organization{Slug: "equipo"}, Project: store.Project{Slug: "jig"}}
	list := debilesVM(context.Background(), ref, 7, []debilitadas.Aviso{
		{Clase: debilitadas.Borrada, Ruta: "a_test.go", Prueba: "<b>x</b>", LineaAntes: 3},
		{Clase: debilitadas.Menos, Ruta: "b_test.go", Prueba: "TestB", Linea: 12, Antes: 5, Despues: 2},
		{Clase: "de otra versión", Ruta: "c_test.go", Prueba: "TestC"},
	})
	if len(list) != 2 {
		t.Fatalf("avisos: %+v", list)
	}
	var out strings.Builder
	if err := vbase.DebilesLista(list, 1).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{`href="/equipo/jig/cambio/7/archivos"`, `href="/equipo/jig/archivo/@7/b_test.go#L12"`,
		"&lt;b&gt;x&lt;/b&gt;", "5 → 2"} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q en:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<b>x</b>") || strings.Contains(html, "TestC") {
		t.Errorf("sobra algo:\n%s", html)
	}
}
