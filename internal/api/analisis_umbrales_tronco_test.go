package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Un umbral marcado para el principal entra en los checks de cada @N, y sin la marca no toca nada.
func TestUmbralEnElPrincipal(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/coverage?format=lcov", admin, "SF:a/b.go\nDA:1,1\nDA:2,0\nend_of_record\n"); code != 201 {
		t.Fatalf("cobertura: %d %v", code, obj)
	}
	url := gateBase + "/analysis/thresholds"
	put := func(body string) {
		t.Helper()
		if code, obj, _ := f.send("PUT", url, admin, body); code != 200 {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}
	put(`{"kind":"coverage","min":80}`)
	if got := f.checkStates(t, "1", admin); len(got) != 0 {
		t.Fatalf("sin la marca: %v", got)
	}
	put(`{"kind":"coverage","min":80,"trunk":true}`)
	if got := f.checkStates(t, "1", admin); got["jighub/cobertura"] != "failure" {
		t.Fatalf("con la marca: %v", got)
	}
	put(`{"kind":"coverage","min":40,"trunk":true}`)
	if got := f.checkStates(t, "1", admin); got["jighub/cobertura"] != "success" {
		t.Fatalf("más bajo: %v", got)
	}
	if code, _, _ := f.send("DELETE", url+"?kind=coverage", admin, ""); code != 204 {
		t.Fatalf("quitar: %d", code)
	}
	if got := f.checkStates(t, "1", admin); got["jighub/cobertura"] != "success" {
		t.Errorf("sin umbral: %v", got)
	}
}
