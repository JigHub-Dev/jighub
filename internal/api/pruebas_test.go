package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

const (
	junitBad = `<testsuite name="s"><testcase name="a" time="2"/><testcase name="b"><failure message="mal">en x/y_test.go:4</failure></testcase></testsuite>`
	junitOK  = `<testsuite name="s"><testcase name="b" time="1"/></testsuite>`
)

func TestResultadosDePruebas(t *testing.T) {
	f := setup(t)
	f.withAnalysis(t, 0)
	f.seedTrunk(t, f.pub, 3)
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	base := "/api/v1/projects/acme/abierto"
	up := base + "/changes/2/analysis/junit"

	if code, _, _ := f.send("POST", up, "", junitBad); code != 401 {
		t.Fatalf("enviar sin token: %d", code)
	}
	if code, obj, _ := f.send("POST", up, land, junitBad); code != 403 {
		t.Fatalf("enviar sin project.checks: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/changes/99/analysis/junit", ci, junitBad); code != 404 {
		t.Fatalf("un @N que no está: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", up, ci, "<html/>"); code != 400 {
		t.Fatalf("lo que no es JUnit: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", up, ci, junitBad); code != 201 || obj["failed"] != float64(1) {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	// Ni el anónimo ni quien solo lee ven nada, tampoco en un proyecto público.
	for _, path := range []string{"/changes/2/tests", "/tests/flaky", "/tests/slow"} {
		if code, _, _ := f.send("GET", base+path, "", ""); code != 401 {
			t.Errorf("%s anónimo: %d", path, code)
		}
		if code, _, _ := f.send("GET", base+path, rd, ""); code != 403 {
			t.Errorf("%s sin project.land: %d", path, code)
		}
	}
	code, obj, list := f.send("GET", base+"/changes/2/tests", land, "")
	if code != 200 || len(list) != 1 || obj["tests"] != float64(2) || obj["failed"] != float64(1) {
		t.Fatalf("ver: %d %v", code, obj)
	}
	if x := list[0].(map[string]any); x["path"] != "x/y_test.go" || x["line"] != float64(4) || x["status"] != "failed" {
		t.Errorf("%v", x)
	}
	if _, _, list := f.send("GET", base+"/tests/flaky", land, ""); len(list) != 0 {
		t.Errorf("todavía no es inestable: %v", list)
	}
	// La repetición sobre el mismo @N: vale lo último, y pasar y fallar sobre lo mismo es inestable.
	if code, obj, _ := f.send("POST", up, ci, junitOK); code != 201 {
		t.Fatalf("repetir: %d %v", code, obj)
	}
	if _, obj, list := f.send("GET", base+"/changes/2/tests", land, ""); len(list) != 0 || obj["failed"] != float64(0) || obj["tests"] != float64(2) {
		t.Errorf("vale lo último: %v", obj)
	}
	if _, _, list := f.send("GET", base+"/tests/flaky", land, ""); len(list) != 1 || list[0].(map[string]any)["name"] != "b" {
		t.Errorf("inestable: %v", list)
	}
	if _, obj, list := f.send("GET", base+"/tests/slow", land, ""); obj["tx"] != float64(2) || len(list) != 2 || list[0].(map[string]any)["name"] != "a" {
		t.Errorf("lentas: %v", obj)
	}
}
