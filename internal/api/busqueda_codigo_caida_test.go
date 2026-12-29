package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/jigd"
)

// Con el buscador fallando, la API contesta 503, nunca cero resultados.
func TestBusquedaDeCodigoConElBuscadorCaido(t *testing.T) {
	f := setup(t)
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO trunk_index_state (project_id, indexed_tip) VALUES ($1, 1)
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	broken := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Files: map[string]string{"a.txt": "aguja\n"}}},
		Answer: func(op string, _ map[string]any) (any, *jigd.Error, bool) {
			return nil, &jigd.Error{Code: "Internal", Message: "roto"}, op == "code_search"
		}})
	f.a.SetTools(api.Tools{JD: broken.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _ := f.send("GET", "/api/v1/search/code?q=aguja+proyecto:acme/abierto", token, "")
	if code != 503 || obj["error"] == nil {
		t.Fatalf("%d %v", code, obj)
	}
}
