package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Cuánto costó un issue y los más caros son de los miembros, también en un proyecto público.
func TestIssueCostOnlyForMembers(t *testing.T) {
	f := setup(t)
	f.withIssues()
	writer := []authz.Action{authz.ProjectRead, authz.ProjectComment}
	ana := f.token(t, f.ana, f.ana, writer...)
	beto := f.token(t, f.beto, f.beto, writer...)
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	for _, base := range []string{priv, pub} {
		if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, eva, eva, authz.ProjectRead)
	for _, path := range []string{"/issues/1/cost", "/stats/issue-costs"} {
		if code, _, _ := f.send("GET", pub+path, "", ""); code != 401 {
			t.Errorf("%s sin token: %d", path, code)
		}
		if code, obj, _ := f.send("GET", pub+path, outsider, ""); code != 403 {
			t.Errorf("%s sin ser miembro: %d %v", path, code, obj)
		}
		if code, _, _ := f.send("GET", priv+path, beto, ""); code != 404 {
			t.Errorf("%s en un proyecto que no lee: %d", path, code)
		}
		if code, obj, _ := f.send("GET", pub+path, ana, ""); code != 200 {
			t.Errorf("%s como miembro: %d %v", path, code, obj)
		}
	}
	code, obj, _ := f.send("GET", priv+"/issues/1/cost", ana, "")
	if code != 200 || obj["total"].(map[string]any)["tokens"] != float64(0) || len(obj["unknown"].([]any)) == 0 {
		t.Fatalf("sin nada anotado: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", priv+"/issues/99/cost", ana, ""); code != 404 {
		t.Fatalf("un issue que no existe: %d", code)
	}
}
