package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestReleaseBrings(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.seedTrunk(t, f.pub, 3)
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	for _, body := range []string{`{"tag":"v0.1","tx":1,"publish":true}`, `{"tag":"v0.2","tx":3,"publish":true}`} {
		if code, o, _ := f.send("POST", base+"/releases", maint, body); code != 201 {
			t.Fatalf("publicar: %d %v", code, o)
		}
	}
	code, o, _, _ := f.get(base+"/releases/v0.2/changes", "")
	if code != 200 || o["since"] != "v0.1" || len(o["changes"].([]any)) != 2 {
		t.Fatalf("desde la anterior: %d %v", code, o)
	}
	if code, o, _, _ = f.get(base+"/releases/latest/changes?since=v0.1", ""); code != 200 || o["tag"] != "v0.2" {
		t.Fatalf("la última: %d %v", code, o)
	}
	if code, o, _, _ = f.get(base+"/releases/v0.1/changes?since=v0.2", ""); code != 422 {
		t.Fatalf("al revés: %d %v", code, o)
	}
	if code, _, _, _ = f.get(base+"/releases/v0.1/changes?since=nada", ""); code != 404 {
		t.Fatalf("versión desconocida: %d", code)
	}
}
