package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// GET …/files busca por nombre en la punta, pide token y no dice nada de un proyecto que no se puede leer.
func TestBusquedaDeArchivosAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"cmd/main.go": "package main\n", "docs/guia.md": "hola\n"}},
	}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	find := func(token, project, query string) (int, string) {
		code, obj, _ := f.send("GET", "/api/v1/projects/acme/"+project+"/files?"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw)
	}
	if code, _ := find("", f.pub.Slug, "q=main"); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw := find(ana, f.pub.Slug, "q=main")
	if code != 200 || !strings.Contains(raw, `"total":1`) || !strings.Contains(raw, "cmd/main.go") || strings.Contains(raw, "guia") {
		t.Fatalf("por nombre: %d %s", code, raw)
	}
	if code, raw := find(ana, f.pub.Slug, "q=lenguaje:markdown"); code != 200 || !strings.Contains(raw, "docs/guia.md") || strings.Contains(raw, "main.go") {
		t.Fatalf("por lenguaje: %d %s", code, raw)
	}
	if code, raw := find(ana, f.pub.Slug, "q="); code != 422 {
		t.Fatalf("sin consulta: %d %s", code, raw)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, raw := find(beto, f.priv.Slug, "q=main"); code != 404 || strings.Contains(raw, "main.go") {
		t.Fatalf("sin acceso: %d %s", code, raw)
	}
}
