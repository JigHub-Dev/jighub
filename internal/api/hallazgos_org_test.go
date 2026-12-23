package api_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestHallazgosAbiertosDeLaOrganizacion(t *testing.T) {
	f := setup(t)
	f.withTools(t) // las rutas de análisis se montan con las herramientas
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, first_tx)
		VALUES ($1, 'Go', 'example.com/x', '1.0.0', 'GO-2026-0001', 'critical', 1)`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/open-findings"
	if code, _, _ := f.send("GET", path, "", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("GET", path, f.token(t, f.ana, f.ana, authz.ProjectRead), ""); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("sin poder entrar cambios: %d %v", code, obj)
	}
	out, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("GET", path, f.token(t, out, out, authz.ProjectRead, authz.ProjectLand), ""); code != 403 {
		t.Fatalf("alguien de fuera: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", path, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand), "")
	if code != 200 || len(obj["data"].([]any)) > 1 {
		t.Fatalf("%d %s", code, fmt.Sprint(obj))
	}
}
