package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La lista de a quién se puede asignar trae a los de la organización, a sus agentes y a los externos con rol, y a nadie más;
// la ve quien puede asignar.
func TestAQuienSePuedeAsignar(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	cora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "cora", DisplayName: "Cora"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "dario", DisplayName: "Darío"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &cora.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	ruta := "/api/v1/projects/acme/cerrado/assignees"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	nombres := func(consulta string) string {
		code, obj, _, _ := f.get(ruta+consulta, maint)
		if code != 200 {
			t.Fatalf("%s: %d %v", consulta, code, obj)
		}
		data, _ := obj["data"].([]any)
		out := []string{}
		for _, x := range data {
			out = append(out, x.(map[string]any)["handle"].(string))
		}
		return strings.Join(out, " ")
	}
	for consulta, quiere := range map[string]string{
		"":          "ana beto claude-ana cora",
		"?q=C":      "claude-ana cora",
		"?q=@be":    "beto",
		"?q=dario":  "",
		"?limit=2":  "ana beto",
		"?q=zzzzzz": "",
	} {
		if got := nombres(consulta); got != quiere {
			t.Errorf("%q: %q, quería %q", consulta, got, quiere)
		}
	}
	lee := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, obj, _, _ := f.get(ruta, lee); code != 403 {
		t.Errorf("sin project.land: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(ruta, ""); code != 401 {
		t.Errorf("anónimo: %d", code)
	}
}
