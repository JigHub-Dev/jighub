package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPIProyectosObservados(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	f.a.SetTools(api.Tools{}) // la lista de observados la registra SetTools
	const list = "/api/v1/user/subscriptions/projects"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.UserCommunity)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead)
	sinPermiso := f.token(t, f.ana, f.ana, authz.ProjectRead)

	if code, obj, _ := f.send("PUT", "/api/v1/projects/acme/abierto/watch", ana, `{"level":"todo"}`); code != 200 {
		t.Fatalf("observar: %d %v", code, obj)
	}
	code, _, arr, _ := f.get(list, ana)
	if code != 200 || len(arr) != 1 {
		t.Fatalf("lista: %d %v", code, arr)
	}
	if row := arr[0].(map[string]any); row["project"] != "acme/abierto" || row["level"] != "todo" {
		t.Errorf("fila: %v", row)
	}
	if code, _, arr, _ := f.get(list+"?level=silencio", ana); code != 200 || len(arr) != 0 {
		t.Errorf("el filtro por nivel no acota: %d %v", code, arr)
	}
	// De lo que no puede leer no sale nada.
	if err := f.q.SetWatch(context.Background(), store.SetWatchParams{UserID: f.beto.ID, ProjectID: f.priv.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	if code, _, arr, _ := f.get(list, beto); code != 200 || len(arr) != 0 {
		t.Errorf("sale un proyecto que no puede leer: %d %v", code, arr)
	}
	if code, obj, _, _ := f.get(list, sinPermiso); code != 403 {
		t.Errorf("sin user.read: %d %v", code, obj)
	}
}
