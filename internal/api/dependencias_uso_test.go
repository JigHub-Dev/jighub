package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// Dónde se usa un paquete: solo salen los proyectos que quien pregunta puede leer.
func TestDondeSeUsaUnPaquete(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetTools(api.Tools{Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	for _, p := range []store.Project{f.pub, f.priv} {
		for _, sql := range []string{
			`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages, knows_direct) VALUES ($1, 'go.mod', 'Go', 1, 1, true)`,
			`INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, since_tx) VALUES ($1, 'go.mod', 'Go', 'example.com/x', '1.0.0', true, false, 1)`,
		} {
			if _, err := f.pool.Exec(ctx, sql, p.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	const path = "/api/v1/orgs/acme/dependency-usage?name=example.com/x"
	member := f.token(t, f.ana, f.ana, authz.ProjectRead)
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)

	if code, _, _ := f.send("GET", path, "", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, arr := f.send("GET", path, member, ""); code != 200 || len(arr) != 2 {
		t.Fatalf("miembro: %d %v", code, arr)
	}
	if code, _, arr := f.send("GET", path, outsider, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("de fuera solo ve el público: %d %v", code, arr)
	}
	if code, _, arr := f.send("GET", path+"&version=9.9.9", member, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("otra versión: %d %v", code, arr)
	}
	if code, obj, _ := f.send("GET", "/api/v1/orgs/acme/dependency-usage", member, ""); code != 400 || errCode(obj) != "invalid_request" {
		t.Fatalf("sin nombre: %d %v", code, obj)
	}
}
