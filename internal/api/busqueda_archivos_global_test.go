package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// GET /api/v1/search/files solo mira y solo cuenta lo que el token puede leer, sin índice de texto.
func TestBuscarArchivosEnTodosLosProyectos(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"Dockerfile": "FROM scratch\n", "main.go": "package main\n"}},
	}})
	f.a.SetTools(api.Tools{JD: fj.Client})
	search := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/files?"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}
	if code, _, _ := search("", "q=Dockerfile"); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	code, raw, obj := search(f.token(t, f.ana, f.ana, authz.ProjectRead), "q=dockerfile")
	if code != 200 || obj["searched"].(float64) != 2 || !strings.Contains(raw, `"cerrado"`) || !strings.Contains(raw, "Dockerfile") || strings.Contains(raw, "main.go") {
		t.Fatalf("con acceso a los dos: %d %s", code, raw)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, raw, obj = search(beto, "q=dockerfile")
	if code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") {
		t.Fatalf("sin acceso al privado: %d %s", code, raw)
	}
	if code, raw, obj = search(beto, "q=dockerfile+proyecto:acme/cerrado"); code != 200 || obj["searched"].(float64) != 0 || strings.Contains(raw, "cerrado") {
		t.Fatalf("proyecto: ajeno: %d %s", code, raw)
	}
	if code, _, _ := search(beto, "q="); code != 422 {
		t.Fatalf("sin consulta: %d", code)
	}
}
