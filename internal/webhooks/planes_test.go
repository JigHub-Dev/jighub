package webhooks_test

import (
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func TestPlanCreadoYTerminadoSoloConNumeros(t *testing.T) {
	e := setup(t)
	all := newRecv(200)
	defer all.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "todo", URL: all.srv.URL, Events: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	p := conv.Project{ID: e.p.ID}
	by := conv.Actor{Name: "ana", Kind: "person"}
	b.PlanCreated(e.ctx, p, by, issues.Plan{Parent: 3, Tasks: []issues.PlanIssue{{Number: 4}, {Number: 5}}})
	b.PlanCompleted(e.ctx, p, by, 3, 2)
	if all.count() != 2 {
		t.Fatalf("entregas: %d", all.count())
	}
	for k, want := range [][]string{{`"type":"plan.created"`, `"tasks":[4,5]`}, {`"type":"plan.completed"`, `"total":2`}} {
		got := compacto(all.hits[k].body)
		for _, w := range append(want, `"number":3`) {
			if !strings.Contains(got, w) {
				t.Errorf("falta %s: %s", w, got)
			}
		}
		if strings.Contains(got, `"title"`) {
			t.Errorf("lleva el título: %s", got)
		}
	}
	// Se ve en el propio issue: también lo recoge un visitante de un proyecto público.
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("recogidos: %d, %v", len(rows), err)
	}
}
