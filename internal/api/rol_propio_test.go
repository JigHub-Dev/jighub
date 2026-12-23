package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// El «no» de un proyecto dice tu rol y el que falta; de un proyecto que no se ve no se dice nada.
func TestElNoDiceElRolPropio(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	path := "/api/v1/projects/acme/cerrado/labels"
	nueva := `{"name":"no","color":"ff0000"}`
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.UserRead}

	code, obj, _ := f.send("POST", path, f.token(t, f.beto, f.beto, perms...), nueva)
	if code != 404 || strings.Contains(fmt.Sprint(obj), "your_role") || strings.Contains(fmt.Sprint(obj), "Tu rol") {
		t.Fatalf("sin verlo: %d %v", code, obj)
	}

	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	lector := f.token(t, f.beto, f.beto, perms...)
	code, obj, _ = f.send("POST", path, lector, nueva)
	e, _ := obj["error"].(map[string]any)
	d, _ := e["details"].(map[string]any)
	if code != 403 || d["your_role"] != "reader" || !strings.Contains(fmt.Sprint(e["message"]), "Tu rol en este proyecto: «Lector».") {
		t.Fatalf("lector: %d %v", code, obj)
	}

	// Con rol de sobra y un token corto, falta el permiso, no el rol.
	code, obj, _ = f.send("POST", path, f.token(t, f.ana, f.ana, authz.ProjectRead), nueva)
	e, _ = obj["error"].(map[string]any)
	d, _ = e["details"].(map[string]any)
	if code != 403 || d["reason"] != "token_permission" || d["your_role"] != "maintainer" {
		t.Fatalf("token corto: %d %v", code, obj)
	}

	jh := jhDe(t, f.servidor(t), lector)
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"que-puedo", "acme/cerrado"}, []string{"rol Lector", "Hace falta el rol «Contribuidor» o más."}},
		{[]string{"proyecto", "ver", "acme/cerrado"}, []string{"tu rol: Lector", "que-puedo acme/cerrado"}},
	} {
		code, out := jh(c.args...)
		for _, want := range c.want {
			if code != 0 || !strings.Contains(out, want) {
				t.Errorf("jh %v: %d, falta %q en %s", c.args, code, want, out)
			}
		}
	}
}
