package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func TestAPICurarColecciones(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE projects SET listed = true`)
	exec(`UPDATE org_members SET role = 'owner' WHERE org_id = $1 AND user_id = $2`, f.org.ID, f.ana.ID)
	perms := []authz.Action{authz.ProjectRead, authz.OrgCollections}
	ana, beto := jhSession(f.ana, perms...), jhSession(f.beto, perms...)
	const base = "/api/v1/collections"
	const nueva = `{"org":"acme","title":"Buenas","projects":["acme/abierto"]}`

	// Sin el permiso no, aunque sea dueña; y ningún token de agente lo lleva.
	if code, body := sendAs(f.h, jhSession(f.ana, authz.ProjectRead), "POST", base, nueva); code != http.StatusForbidden {
		t.Fatalf("sin el permiso: %d %s", code, body)
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, obj, _ := f.send("POST", base, bot, nueva); code != http.StatusForbidden {
		t.Fatalf("un agente sin permiso: %d %v", code, obj)
	}
	if code, body := sendAs(f.h, beto, "POST", base, nueva); code != http.StatusForbidden {
		t.Fatalf("quien no es dueño: %d %s", code, body)
	}
	if code, body := sendAs(f.h, ana, "POST", base, `{"title":"De la instalación"}`); code != http.StatusForbidden {
		t.Fatalf("las de la instalación, en la web: %d %s", code, body)
	}
	if code, body := sendAs(f.h, ana, "POST", base, nueva); code != http.StatusCreated {
		t.Fatalf("crear: %d %s", code, body)
	}
	if code, body := sendAs(f.h, beto, "PATCH", base+"/buenas", `{"title":"Mía"}`); code != http.StatusForbidden {
		t.Fatalf("otro dueño de nada no la cambia: %d %s", code, body)
	}
	if code, body := sendAs(f.h, beto, "DELETE", base+"/buenas", ""); code != http.StatusForbidden {
		t.Fatalf("ni la borra: %d %s", code, body)
	}
	if code, body := sendAs(f.h, ana, "PATCH", base+"/buenas", `{"remove_projects":["acme/abierto"]}`); code != http.StatusOK {
		t.Fatalf("quitar un proyecto: %d %s", code, body)
	}
	// Vacía, solo existe para quien la cura.
	if code, body := sendAs(f.h, beto, "DELETE", base+"/buenas", ""); code != http.StatusNotFound {
		t.Fatalf("la que no se ve no se delata: %d %s", code, body)
	}
	if code, body := sendAs(f.h, ana, "DELETE", base+"/buenas", ""); code != http.StatusNoContent {
		t.Fatalf("borrar: %d %s", code, body)
	}
}
