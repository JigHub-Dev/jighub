package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// A un miembro frenado por el permiso base se le dice la causa; a quien no es de la organización, nada de ella.
func TestElNoPorPermisoBaseDiceLaCausaSoloAMiembros(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, sql := range []string{
		`UPDATE projects SET visibility = 'public' WHERE slug = 'cerrado'`,
		`INSERT INTO org_member_privileges (org_id, base_role) SELECT id, 'reader' FROM organizations WHERE slug = 'acme'`,
	} {
		if _, err := f.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	fuera, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/projects/acme/cerrado/what-can-i-do"
	denied := func(u store.User) map[string]any {
		t.Helper()
		code, body, _, _ := f.get(path, f.token(t, u, u, authz.ProjectRead, authz.ProjectLand))
		if code != 200 {
			t.Fatalf("%s: %d %v", u.Handle, code, body)
		}
		for _, x := range body["cannot"].([]any) {
			if d := x.(map[string]any); d["permission"] == string(authz.ProjectLand) {
				return d
			}
		}
		t.Fatalf("%s puede escribir: %v", u.Handle, body["can"])
		return nil
	}
	// beto solo tiene lo de la organización en «cerrado»; ana además tiene ahí un rol propio, al que el permiso base no pesa.
	if d := denied(f.beto); d["reason"] != "org_policy" || !strings.Contains(d["how"].(string), "como mucho el rol") {
		t.Errorf("miembro: %v", d)
	}
	if d := denied(fuera); d["reason"] == "org_policy" || strings.Contains(d["how"].(string), "como mucho el rol") {
		t.Errorf("a quien no es de la organización: %v", d)
	}
}
