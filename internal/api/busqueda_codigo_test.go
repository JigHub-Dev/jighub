package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// GET /api/v1/search/code solo mira y solo cuenta lo que el token puede leer.
func TestBusquedaDeCodigoAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"main.go": "package main\n\nfunc Agujero() {}\n"}},
	}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	for _, p := range []store.Project{f.pub, f.priv} {
		snap, err := codesearch.Walk(ctx, fj.Client, p.JigdProject, 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (&codesearch.Indexer{DB: f.pool, Jigd: fj.Client}).Ensure(ctx, p.ID, p.JigdProject, snap); err != nil {
			t.Fatal(err)
		}
		if err := codesearch.SetState(ctx, f.pool, p.ID, codesearch.State{Tx: 1, Files: len(snap.Files)}); err != nil {
			t.Fatal(err)
		}
	}
	search := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/code?"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}

	if code, _, _ := search("", "q=Agujero"); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw, obj := search(ana, "q=Agujero&word=true")
	if code != 200 || obj["searched"].(float64) != 2 || obj["matches"].(float64) != 2 || !strings.Contains(raw, `"cerrado"`) {
		t.Fatalf("con acceso a los dos: %d %s", code, raw)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, raw, obj = search(beto, "q=Agujero")
	if code != 200 || obj["searched"].(float64) != 1 || obj["matches"].(float64) != 1 || strings.Contains(raw, "cerrado") || obj["next"] != nil {
		t.Fatalf("sin acceso al privado: %d %s", code, raw)
	}
	// Por su nombre, como si no existiera.
	if code, raw, obj = search(beto, "q=Agujero+proyecto:acme/cerrado"); code != 200 || obj["searched"].(float64) != 0 || strings.Contains(raw, "cerrado") {
		t.Fatalf("proyecto: ajeno: %d %s", code, raw)
	}
	// Un token limitado a un proyecto no alcanza los demás, aunque su dueña sí.
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = search(only, "q=Agujero"); code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") {
		t.Fatalf("token de un proyecto: %d %s", code, raw)
	}
	if code, _, _ = search(ana, "q="); code != 422 {
		t.Fatalf("sin consulta: %d", code)
	}
	if code, _, _ = search(ana, "q=%28&regex=true"); code != 422 {
		t.Fatalf("expresión rota: %d", code)
	}
}
