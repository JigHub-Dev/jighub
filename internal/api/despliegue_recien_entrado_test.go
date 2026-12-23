package api_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

// Un despliegue justo tras el land: ni el índice ni la punta guardada tienen todavía el @N, y aun así se apunta.
func TestSeDespliegaUnCambioRecienEntrado(t *testing.T) {
	log := func(op string, args map[string]any) (any, string) {
		if op != "log" {
			return jigHandler(op, args)
		}
		rec := map[string]any{"tx": 1, "parent": 0, "agent": "otro", "kind": map[string]any{"type": "land"}, "files": 1, "motive": "cambio", "time_unix_ms": 1797865682778}
		return map[string]any{"project": "abierto", "tip": 1, "records": []any{rec}}, ""
	}
	f := setup(t)
	f.withToolsJig(t, log)
	svc := f.withDeployments(t)
	f.projectRole(t, f.pub, f.ana, "maintainer")
	if _, _, err := svc.SaveEnvironment(t.Context(), f.pub, whoOf(f.ana), deployments.EnvironmentInput{Name: "pruebas"}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectDeploy)
	url := "/api/v1/projects/acme/abierto/deployments"
	if code, obj, _ := f.send("POST", url, tok, `{"environment":"pruebas","tx":99}`); code != 422 {
		t.Fatalf("un @N que no existe: %d %v", code, obj)
	}
	// Comprobarlo antes de pedirlo tampoco lo niega por ir el índice detrás.
	if _, err := f.pool.Exec(t.Context(), "DELETE FROM trunk_index; DELETE FROM trunk_index_state"); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/environments/pruebas/check?tx=1", tok, ""); code != 200 || obj["accepted"] != true {
		t.Fatalf("comprobar un @N sin indexar: %d %v", code, obj)
	}
	// Se olvida otra vez para que el @1 vuelva a estar recién entrado.
	if _, err := f.pool.Exec(t.Context(), "DELETE FROM trunk_index; DELETE FROM trunk_index_state"); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", url, tok, `{"environment":"pruebas","tx":1}`); code != 201 {
		t.Fatalf("un @N sin indexar: %d %v", code, obj)
	}
}
