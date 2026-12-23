package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// `cola:si|no` en la lista de issues: cuenta para los miembros; a quien no lo es no le dice qué está en la cola.
func TestIssueQueueFilter(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	const pub = "/api/v1/projects/acme/abierto"
	for range 2 {
		if code, obj, _ := f.send("POST", pub+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", pub+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, eva, eva, authz.ProjectRead)
	for _, x := range []struct {
		who, query string
		want       []float64
	}{
		{ana, "cola:si", []float64{1}},
		{ana, "cola:no", []float64{2}},
		{outsider, "cola:si", nil},
		{outsider, "cola:no", nil},
	} {
		code, _, list := f.send("GET", pub+"/issues?q=is:open+"+x.query, x.who, "")
		if code != 200 || len(list) != len(x.want) {
			t.Fatalf("%s: %d %v", x.query, code, list)
		}
		for k, n := range x.want {
			if got := list[k].(map[string]any)["number"]; got != n {
				t.Errorf("%s: %v", x.query, got)
			}
		}
	}
}
