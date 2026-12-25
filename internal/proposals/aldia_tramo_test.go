package proposals_test

import (
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// Unir en el derivado solo un tramo del original no da por traído lo de antes del tramo.
func TestUnirUnTramoDelOriginalNoDaPorTraidoLoAnterior(t *testing.T) {
	e := newPullEnv(t) // cortado en @1; el original ya va por @2
	e.jig.seed("app", map[string]string{"a": "1\n2\ntres\n", "b": "y\n", "nuevo": "del original\n"})
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "b", Op: "modify"}}}
	pr, err := e.svc.Create(e.ctx, e.fork, e.ana, proposals.Input{Title: "Del original", Source: &proposals.SourceInput{Project: e.orig, From: 2, To: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Merge(e.ctx, e.fork, "/equipo/app-ana", e.ana, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	if st := e.synced(t); st.Synced != 1 {
		t.Fatalf("lo de @2 sigue sin traer: %+v", st)
	}
}
