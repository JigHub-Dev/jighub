package api_test

import (
	"context"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestAnalisisDeUnaVersionDePropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &ownersJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, Analysis: &analysis.Service{Q: f.q, Pool: f.pool}})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	sarif := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"vet"}},"results":[
{"ruleId":"R1","message":{"text":"mal"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"docs/guia.md"},"region":{"startLine":1}}}]},
{"ruleId":"R1","message":{"text":"fuera"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"otro.go"},"region":{"startLine":1}}}]}]}]}`
	up := base + "/1/analysis/sarif"
	if code, _, _ := f.send("POST", up+"?version=1", beto, sarif); code != 403 {
		t.Errorf("sin project.checks: %d", code)
	}
	if code, _, _ := f.send("POST", up+"?version=2", ci, sarif); code != 409 {
		t.Errorf("otra versión: %d", code)
	}
	if code, o, _ := f.send("POST", up+"?version=1", ci, sarif); code != 201 {
		t.Fatalf("enviar: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/analysis", land)
	reports, _ := o["reports"].([]any)
	if code != 200 || len(reports) != 1 {
		t.Fatalf("leer: %d %v", code, o)
	}
	r := reports[0].(map[string]any)
	findings, _ := r["findings"].([]any)
	if len(findings) != 1 || r["omitted"] != float64(1) || findings[0].(map[string]any)["path"] != "docs/guia.md" {
		t.Errorf("solo lo de la versión: %v", r)
	}
	if n := f.analysisRows(t, "analysis_report"); n != 0 {
		t.Errorf("no son informes del proyecto: %d", n)
	}
	// Con una versión nueva sin informes se dice cuál anterior los tiene.
	if _, err := svc.AddRevision(context.Background(), f.pub, f.beto, 1, proposals.Input{Files: []proposals.FileInput{{Path: "docs/guia.md", Content: []byte("y\n")}}}); err != nil {
		t.Fatal(err)
	}
	code, o, _, _ = f.get(base+"/1/analysis", land)
	reports, _ = o["reports"].([]any)
	if code != 200 || len(reports) != 0 || o["version"] != float64(2) || o["earlier_version"] != float64(1) {
		t.Errorf("versión sin informes: %d %v", code, o)
	}
}
