package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// La lista la ve quien lee el código; los avisos, quien puede entrar cambios; descartarlos, quien mantiene.
func TestDependenciasPermisos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetTools(api.Tools{Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})

	ids := map[string]string{}
	for _, p := range []store.Project{f.pub, f.priv} {
		for _, sql := range []string{
			`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages, knows_direct) VALUES ($1, 'go.mod', 'Go', 1, 1, true)`,
			`INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, since_tx) VALUES ($1, 'go.mod', 'Go', 'example.com/x', '1.0.0', true, false, 1)`,
		} {
			if _, err := f.pool.Exec(ctx, sql, p.ID); err != nil {
				t.Fatal(err)
			}
		}
		var id string
		if err := f.pool.QueryRow(ctx, `INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, first_tx)
			VALUES ($1, 'Go', 'example.com/x', '1.0.0', 'GO-2026-0001', 'high', 1) RETURNING id::text`, p.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[p.Slug] = id
	}

	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, carla, carla, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	lander := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	contributor := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	maintainer := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)

	pub, priv := "/api/v1/projects/acme/abierto/dependencies", "/api/v1/projects/acme/cerrado/dependencies"

	// En un proyecto público la lista y el SBOM son de cualquiera; los avisos, no.
	if code, _, arr := f.send("GET", pub, "", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("lista anónima: %d %v", code, arr)
	}
	if code, obj, _ := f.send("GET", pub+"/sbom", "", ""); code != 200 || obj["spdxVersion"] == nil {
		t.Fatalf("SBOM anónimo: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", pub+"/alerts", "", ""); code != 401 {
		t.Fatalf("avisos sin token: %d", code)
	}
	for name, tok := range map[string]string{"de fuera": outsider, "solo lectura": reader} {
		if code, obj, _ := f.send("GET", pub+"/alerts", tok, ""); code != 403 || errCode(obj) != "forbidden" {
			t.Fatalf("avisos %s: %d %v", name, code, obj)
		}
	}
	if code, _, arr := f.send("GET", pub+"/alerts", lander, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("avisos de quien entra cambios: %d %v", code, arr)
	}

	// En uno privado, quien no lo lee no sabe ni que existe.
	for _, path := range []string{priv, priv + "/status", priv + "/sbom", priv + "/alerts"} {
		if code, _, _ := f.send("GET", path, contributor, ""); code != 404 {
			t.Fatalf("%s sin lectura: %d", path, code)
		}
	}

	// Descartar es de quien mantiene, con motivo.
	if code, _, _ := f.send("POST", pub+"/alerts/"+ids["abierto"]+"/dismiss", contributor, `{"reason":"x"}`); code != 403 {
		t.Fatalf("un contribuidor descartó: %d", code)
	}
	one := priv + "/alerts/" + ids["cerrado"]
	if code, obj, _ := f.send("POST", one+"/dismiss", maintainer, `{"reason":""}`); code != 422 || errCode(obj) != "invalid" {
		t.Fatalf("sin motivo: %d %v", code, obj)
	}
	// El aviso de otro proyecto no se toca desde este.
	if code, _, _ := f.send("POST", priv+"/alerts/"+ids["abierto"]+"/dismiss", maintainer, `{"reason":"x"}`); code != 404 {
		t.Fatalf("aviso ajeno: %d", code)
	}
	if code, obj, _ := f.send("POST", one+"/dismiss", maintainer, `{"reason":"No llamamos a esa función"}`); code != 204 {
		t.Fatalf("descartar: %d %v", code, obj)
	}
	if code, _, arr := f.send("GET", priv+"/alerts", maintainer, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("abiertos tras descartar: %d %v", code, arr)
	}
	if code, obj, _ := f.send("POST", one+"/dismiss", maintainer, `{"reason":"otra vez"}`); code != 409 {
		t.Fatalf("descartar dos veces: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", one+"/reopen", maintainer, ""); code != 204 {
		t.Fatalf("reabrir: %d %v", code, obj)
	}
}
