package api_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Los filtros de ?q= estrechan la búsqueda y no abren nada: lo que no se lee sigue sin salir ni contar.
func TestAPIBuscarDiscusionesConFiltros(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.a.SetTools(api.Tools{SearchDB: f.pool})
	if _, err := f.pool.Exec(context.Background(), `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	for path, body := range map[string]string{
		"abierto": `{"category":"preguntas","title":"¿Cómo se despliega?","body":"Pregunto."}`,
		"cerrado": `{"category":"ideas","title":"Una idea guardada","body":"Secreto."}`,
	} {
		if code, obj, _ := f.send("POST", "/api/v1/projects/acme/"+path+"/discussions", ana, body); code != http.StatusCreated {
			t.Fatalf("abrir en %s: %d %v", path, code, obj)
		}
	}
	count := func(token, query string) int {
		t.Helper()
		code, obj, rows := f.send("GET", "/api/v1/search/discussions?q="+url.QueryEscape(query), token, "")
		if code != http.StatusOK {
			t.Fatalf("%q: %d %v", query, code, obj)
		}
		return len(rows)
	}
	for query, want := range map[string]int{
		"categoria:ideas": 1, "-categoria:ideas": 1, "autor:yo": 2, "-autor:yo": 0, "is:sin-responder": 1,
		"respuesta:agente": 0, "is:persona": 2, "is:agente": 0, "proyecto:abierto": 1, "org:nadie": 0,
		"sin:etiqueta": 2, "etiqueta:error": 0, "orden:comentados": 2, "creado:<2000-01-01": 0,
	} {
		if got := count(ana, query); got != want {
			t.Errorf("%q: %d, quería %d", query, got, want)
		}
	}
	if got := count(beto, "categoria:ideas"); got != 0 {
		t.Fatalf("lo que no lee no sale: %d", got)
	}
	if code, obj, _ := f.send("GET", "/api/v1/search/discussions?q=asignado:ana", ana, ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("filtro que no existe: %d %v", code, obj)
	}
}
