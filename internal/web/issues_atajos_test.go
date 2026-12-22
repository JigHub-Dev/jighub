package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// Los atajos de issues pulsan lo que la página pinta (web/src/js/issues.js): el enlace para abrir otro solo sale a quien puede.
func TestIssuesAtajosControles(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	e.post(t, base, url.Values{"titulo": {"Uno"}, "plantilla": {"-"}, "body": {"x"}}, nil)

	nuevo := `href="` + base + `/nuevo"`
	mustContain(t, "ficha", body(e.get(t, base+"/1")), "data-issue", nuevo)
	mustContain(t, "lista", body(e.get(t, base)), nuevo, `data-filtro="etiqueta"`, `data-filtro="asignado"`, `data-filtro="hito"`)
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	w := e.anon(t, base+"/1")
	if w.Code != http.StatusOK {
		t.Fatalf("ficha pública: %d", w.Code)
	}
	mustNotContain(t, "ficha sin cuenta", body(w), nuevo)
}
