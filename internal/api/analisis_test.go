package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const sarifOne = `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"vet","rules":[{"id":"R1","properties":{"tags":["security"],"security-severity":"9.1"}}]}},
"results":[{"ruleId":"R1","message":{"text":"mal"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"a/b.go"},"region":{"startLine":3}}}]}]}]}`

const sarifNone = `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"vet"}},"results":[]}]}`

// doubt deja el proyecto como lo encuentra quien decide que jig ya tiene otro con ese nombre.
func (f *fixture) doubt(t *testing.T, p store.Project) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), "UPDATE projects SET jigd_doubt_ms = 1 WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) withAnalysis(t *testing.T, perHour int) {
	t.Helper()
	f.a.SetTools(api.Tools{Analysis: &analysis.Service{Q: f.q, Pool: f.pool}, AnalysisPerHour: perHour})
}

func (f *fixture) analysisRows(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnalisisPermisos(t *testing.T) {
	f := setup(t)
	f.withAnalysis(t, 0)
	f.seedTrunk(t, f.pub, 3)
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	// beto contribuye pero no mantiene: aunque el token lo declare, no descarta.
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	base := "/api/v1/projects/acme/abierto"
	up := base + "/changes/2/analysis/sarif"

	if code, _, _ := f.send("POST", up, "", sarifOne); code != 401 {
		t.Fatalf("enviar sin token: %d", code)
	}
	for _, tok := range []string{rd, land} {
		if code, obj, _ := f.send("POST", up, tok, sarifOne); code != 403 {
			t.Fatalf("enviar sin project.checks: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", base+"/changes/99/analysis/sarif", ci, sarifOne); code != 404 {
		t.Fatalf("un @N que no está: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", up, ci, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}

	// Proyecto público: ni el anónimo ni quien solo lee ven nada.
	for _, path := range []string{"/analysis/findings", "/analysis/reports", "/analysis/coverage"} {
		if code, _, _ := f.send("GET", base+path, "", ""); code != 401 {
			t.Errorf("%s anónimo: %d", path, code)
		}
		for _, tok := range []string{rd, ci} {
			if code, obj, _ := f.send("GET", base+path, tok, ""); code != 403 {
				t.Errorf("%s sin project.land: %d %v", path, code, obj)
			}
		}
	}
	code, obj, list := f.send("GET", base+"/analysis/findings", land, "")
	if code != 200 || len(list) != 1 {
		t.Fatalf("quien entra cambios lee: %d %v", code, obj)
	}
	id := list[0].(map[string]any)["id"].(string)
	_, _, reports := f.send("GET", base+"/analysis/reports", land, "")
	report := reports[0].(map[string]any)["id"].(string)

	for _, tok := range []string{land, ci, beto} {
		if code, _, _ := f.send("POST", base+"/analysis/findings/"+id+"/dismiss", tok, `{"reason":"no aplica"}`); code != 403 {
			t.Errorf("descartar sin mantener: %d", code)
		}
		if code, _, _ := f.send("POST", base+"/analysis/findings/"+id+"/reopen", tok, ""); code != 403 {
			t.Errorf("reabrir sin mantener: %d", code)
		}
		if code, _, _ := f.send("DELETE", base+"/analysis/reports/"+report, tok, ""); code != 403 {
			t.Errorf("borrar sin mantener: %d", code)
		}
	}
	if f.analysisRows(t, "analysis_report") != 1 || f.analysisRows(t, "analysis_dismissal") != 0 {
		t.Fatal("un rechazo cambió algo")
	}

	// El resultado de un proyecto no se toca desde la ruta de otro.
	if code, _, _ := f.send("POST", "/api/v1/projects/acme/cerrado/analysis/findings/"+id+"/dismiss", admin, `{"reason":"x"}`); code != 404 {
		t.Errorf("descartar desde otro proyecto: %d", code)
	}

	// Descartar pide motivo; el descarte vale para el siguiente envío y se reabre.
	if code, _, _ := f.send("POST", base+"/analysis/findings/"+id+"/dismiss", admin, `{"reason":"  "}`); code != 422 {
		t.Errorf("sin motivo: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/analysis/findings/"+id+"/dismiss", admin, `{"reason":"es de una prueba"}`); code != 204 {
		t.Fatalf("descartar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/changes/3/analysis/sarif", ci, sarifOne); code != 201 {
		t.Fatalf("segundo envío: %d %v", code, obj)
	}
	if _, _, open := f.send("GET", base+"/analysis/findings", land, ""); len(open) != 0 {
		t.Fatalf("el descarte no siguió: %v", open)
	}
	_, _, gone := f.send("GET", base+"/analysis/findings?state=dismissed", land, "")
	if len(gone) != 1 {
		t.Fatalf("descartados: %v", gone)
	}
	again := gone[0].(map[string]any)["id"].(string)
	if code, _, _ := f.send("POST", base+"/analysis/findings/"+again+"/reopen", admin, ""); code != 204 {
		t.Fatal("no reabrió")
	}
	if code, _, _ := f.send("POST", base+"/analysis/findings/"+again+"/reopen", admin, ""); code != 409 {
		t.Error("reabrir lo abierto debe dar 409")
	}

	// Un envío sin resultados en un @N posterior da por arreglado lo anterior; reenviar el mismo @N sustituye.
	if code, _, _ := f.send("POST", base+"/changes/3/analysis/sarif", ci, sarifNone); code != 201 {
		t.Fatal("no sustituyó")
	}
	if _, _, open := f.send("GET", base+"/analysis/findings", land, ""); len(open) != 0 {
		t.Fatalf("lo arreglado sigue abierto: %v", open)
	}
	if n := f.analysisRows(t, "analysis_report"); n != 2 {
		t.Fatalf("informes: %d", n)
	}

	// Borrar un informe se lleva sus resultados.
	if code, _, _ := f.send("DELETE", base+"/analysis/reports/"+report, admin, ""); code != 204 {
		t.Fatal("no borró")
	}
	if code, _, _ := f.send("DELETE", base+"/analysis/reports/"+report, admin, ""); code != 404 {
		t.Error("borrar dos veces")
	}
	if n := f.analysisRows(t, "analysis_finding"); n != 0 {
		t.Fatalf("quedaron resultados sin informe: %d", n)
	}
}

func TestAnalisisEntradaYRitmo(t *testing.T) {
	f := setup(t)
	f.withAnalysis(t, 3)
	f.seedTrunk(t, f.pub, 1)
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	base := "/api/v1/projects/acme/abierto/changes/1/analysis"

	if code, obj, _ := f.send("POST", base+"/sarif", ci, `{"version":"1.0.0","runs":[]}`); code != 400 {
		t.Fatalf("versión: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/sarif", ci, `{"version":"2.1.0","x":`+strings.Repeat("[", analysis.MaxDepth+1)); code != 413 {
		t.Fatalf("anidado: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/coverage?format=lcov", ci, "SF:a.go\nDA:1,1\nend_of_record\n"); code != 201 {
		t.Fatalf("lcov: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/sarif", ci, sarifNone); code != 429 || errCode(obj) != "rate_limited" {
		t.Fatalf("ritmo: %d %v", code, obj)
	}
}

// Al desligar el proyecto de jig, los @N pasan a ser de otro: no queda nada.
func TestAnalisisSeBorraAlDesligar(t *testing.T) {
	f := setup(t)
	f.withAnalysis(t, 0)
	f.seedTrunk(t, f.pub, 1)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto"
	if code, obj, _ := f.send("POST", base+"/changes/1/analysis/sarif", admin, sarifOne); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/changes/1/analysis/coverage?format=lcov", admin, "SF:a.go\nDA:1,0\nend_of_record\n"); code != 201 {
		t.Fatalf("cobertura: %d %v", code, obj)
	}
	_, _, list := f.send("GET", base+"/analysis/findings", admin, "")
	id := list[0].(map[string]any)["id"].(string)
	if code, _, _ := f.send("POST", base+"/analysis/findings/"+id+"/dismiss", admin, `{"reason":"x"}`); code != 204 {
		t.Fatal("no descartó")
	}
	f.doubt(t, f.pub) // solo se desliga un proyecto en duda
	if n, err := f.q.UnlinkProject(context.Background(), store.UnlinkProjectParams{ID: f.pub.ID, OldName: "abierto", NewName: "abierto-desligado"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	for _, table := range []string{"analysis_report", "analysis_finding", "analysis_coverage", "analysis_dismissal", "analysis_alerted"} {
		if n := f.analysisRows(t, table); n != 0 {
			t.Errorf("%s conserva %d filas", table, n)
		}
	}
}
