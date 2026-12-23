package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
)

// PUT …/proposals/{n}/milestone pone el hito por título, lo dice el detalle y pide project.land.
func TestHitoDeUnaPropuestaPorAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	l := labels.New(f.q, cs)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, l), Conv: cs, Labels: l})

	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment, authz.ProjectLand)
	project := "/api/v1/projects/acme/abierto"
	if code, o, _ := f.send("POST", project+"/proposals", beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", project+"/milestones", beto, `{"title":"v1"}`); code != 201 {
		t.Fatalf("hito: %d %v", code, o)
	}
	ruta := project + "/proposals/1/milestone"
	sin := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, o, _ := f.send("PUT", ruta, sin, `{"milestone":"v1"}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, beto, `{}`); code != 400 {
		t.Fatalf("sin milestone: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, beto, `{"milestone":"no existe"}`); code < 400 || code >= 500 {
		t.Fatalf("hito que no está: %d %v", code, o)
	}
	code, o, _ := f.send("PUT", ruta, beto, `{"milestone":"V1"}`)
	if m, _ := o["milestone"].(map[string]any); code != 200 || m["title"] != "v1" {
		t.Fatalf("poner: %d %v", code, o)
	}
	code, o, _ = f.send("GET", project+"/proposals/1", beto, "")
	if m, _ := o["milestone"].(map[string]any); code != 200 || m["title"] != "v1" {
		t.Fatalf("detalle: %d %v", code, o)
	}
	code, o, _ = f.send("PUT", ruta, beto, `{"milestone":""}`)
	if code != 200 || o["milestone"] != nil {
		t.Fatalf("quitar: %d %v", code, o)
	}
}
