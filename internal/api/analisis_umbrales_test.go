package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Los umbrales de las propuestas: de fábrica no bloquean, el bloqueo lo pone una persona y sin informe tampoco se une.
func TestAnalisisUmbralesDePropuesta(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &ownersJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, Analysis: &analysis.Service{Q: f.q, Pool: f.pool}})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	for _, id := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &id.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings}
	admin := f.token(t, f.ana, f.ana, perms...)
	bot := f.token(t, f.bot, f.ana, perms...)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	url := gateBase + "/analysis/thresholds"
	for body, want := range map[string]int{
		`{"kind":"coverage"}`:                        422,
		`{"kind":"otra"}`:                            422,
		`{"kind":"coverage","min":50,"blocks":true}`: 403,
		`{"kind":"findings","level":"warning"}`:      200,
		`{"kind":"coverage","min":50}`:               200,
	} {
		if code, obj, _ := f.send("PUT", url, bot, body); code != want {
			t.Errorf("agente %s: %d %v", body, code, obj)
		}
	}
	if code, _, _ := f.send("PUT", url, beto, `{"kind":"coverage","min":1}`); code != 403 && code != 404 {
		t.Errorf("sin mantener: %d", code)
	}
	if code, _, _ := f.send("DELETE", url+"?kind=coverage", bot, ""); code != 403 {
		t.Errorf("un agente no quita: %d", code)
	}

	base := gateBase + "/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	pr, err := svc.Get(ctx, f.pub, 1)
	if err != nil {
		t.Fatal(err)
	}
	needs := func(canLand bool) map[string]proposals.MergeNeed {
		t.Helper()
		got, err := svc.ToMerge(ctx, f.pub, pr, proposals.Asker{User: f.ana, Member: true, CanLand: canLand}, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]proposals.MergeNeed{}
		for _, n := range got.Items {
			if strings.HasPrefix(n.Key, "analysis") {
				out[n.Key] = n
			}
		}
		return out
	}
	// Sin informes y sin bloqueo: se enseña y no impide.
	if got := needs(true); len(got) != 2 || !got["analysis-1"].Optional || got["analysis-1"].State == proposals.NeedDone {
		t.Errorf("señal sin informes: %+v", got)
	}
	if got := needs(false); len(got) != 0 {
		t.Errorf("quien no une no ve las señales: %+v", got)
	}

	sarif := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"vet"}},"results":[
{"ruleId":"R1","message":{"text":"mal"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"docs/guia.md"},"region":{"startLine":1}}}]}]}]}`
	if code, o, _ := f.send("POST", base+"/1/analysis/sarif?version=1", bot, sarif); code != 201 {
		t.Fatalf("sarif: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/analysis/coverage?version=1&format=lcov", bot, "SF:docs/guia.md\nDA:1,0\nend_of_record\n"); code != 201 {
		t.Fatalf("cobertura: %d %v", code, o)
	}
	results, err := (&analysis.Service{Q: f.q}).CheckProposal(ctx, f.pub.ID, pr.ID, pr.Rev)
	if err != nil || analysis.Failing(results) != 2 || analysis.Holds(results) != "" {
		t.Fatalf("los dos fallan y ninguno bloquea: %+v %v", results, err)
	}

	// La propuesta enseña cada umbral en el idioma de quien mira.
	all, err := svc.ToMerge(ctx, f.pub, pr, proposals.Asker{User: f.ana, Member: true, CanLand: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	es := needs(true)
	for _, n := range all.In(idioma.Con(ctx, "en")).Items {
		if old, ok := es[n.Key]; ok && (n.Title == old.Title || n.Detail == old.Detail) {
			t.Errorf("sin traducir: %q %q", n.Title, n.Detail)
		}
	}

	// Una persona enciende el bloqueo.
	if code, o, _ := f.send("PUT", url, admin, `{"kind":"coverage","min":50,"blocks":true}`); code != 200 {
		t.Fatalf("bloqueo: %d %v", code, o)
	}
	results, err = (&analysis.Service{Q: f.q}).CheckProposal(ctx, f.pub.ID, pr.ID, pr.Rev)
	if err != nil || !strings.Contains(analysis.Holds(results), "0 de 1") {
		t.Fatalf("bloquea: %+v %v", results, err)
	}
	if got := needs(false); got["analysis"].Title == "" || got["analysis"].Detail != "" {
		t.Errorf("a quien no une, sin detalle: %+v", got)
	}
	// Lo que bloquea no lo toca un agente.
	for _, body := range []string{`{"kind":"coverage","min":90}`, `{"kind":"coverage","min":10,"blocks":true}`} {
		if code, o, _ := f.send("PUT", url, bot, body); code != 403 {
			t.Errorf("agente %s: %d %v", body, code, o)
		}
	}
	if code, _, _ := f.send("DELETE", url+"?kind=coverage", admin, ""); code != 204 {
		t.Errorf("quitar: %d", code)
	}
	if code, _, _ := f.send("DELETE", url+"?kind=coverage", admin, ""); code != 404 {
		t.Errorf("ya no está: %d", code)
	}
}
