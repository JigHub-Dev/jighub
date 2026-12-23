package api_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// `q` de la lista de un proyecto acepta los filtros de la búsqueda, y los parámetros mandan sobre lo mismo escrito.
func TestAPIListaDeDiscusionesConFiltros(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.a.SetTools(api.Tools{SearchDB: f.pool})
	if _, err := f.pool.Exec(context.Background(), `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	const base = "/api/v1/projects/acme/abierto/discussions"
	for _, body := range []string{
		`{"category":"preguntas","title":"¿Cómo se despliega?","body":"Pregunto."}`,
		`{"category":"ideas","title":"Una idea","body":"Propongo."}`,
	} {
		if code, obj, _ := f.send("POST", base, ana, body); code != http.StatusCreated {
			t.Fatalf("abrir: %d %v", code, obj)
		}
	}
	for query, want := range map[string]int{
		"q=" + url.QueryEscape("categoria:ideas"):                         1,
		"q=" + url.QueryEscape("is:sin-responder"):                        1,
		"q=" + url.QueryEscape("autor:yo orden:comentados"):               2,
		"q=" + url.QueryEscape("categoria:ideas") + "&category=preguntas": 1,
		"q=" + url.QueryEscape("motivo:resuelta"):                         0,
	} {
		code, obj, rows := f.send("GET", base+"?"+query, ana, "")
		if code != http.StatusOK || len(rows) != want {
			t.Errorf("%s: %d %v, %d filas y quería %d", query, code, obj, len(rows), want)
		}
	}
	if code, obj, _ := f.send("GET", base+"?q=asignado:ana", ana, ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("filtro que no existe: %d %v", code, obj)
	}
}
