package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestUnTroncoPorDentro(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectTrunks)
	if code, o, _ := f.send("POST", base+"/trunks", maint, `{"name":"v1","purpose":"mantenimiento 1.x"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/trunks/v1", "")
	tr, _ := o["trunk"].(map[string]any)
	if code != 200 || tr["name"] != "v1" || o["pending"] == nil || o["changes"] == nil {
		t.Fatalf("ver: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/trunks/nada", ""); code != 404 || errCode(o) != "not_found" {
		t.Fatalf("no existe: %d %v", code, o)
	}
}
