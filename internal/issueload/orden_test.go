package issueload_test

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
)

// El orden puesto a mano entre sub-issues es el mismo en el destino.
func TestElOrdenDeLosSubIssuesViaja(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"Padre", "Uno", "Dos", "Tres"} {
		if _, err := iss.Create(ctx, cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{2, 3, 4} {
		if err := iss.SetParent(ctx, cp, n, ana, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := iss.OrderChildren(ctx, cp, 1, []int{4, 2, 3}); err != nil {
		t.Fatal(err)
	}

	to := e.another(t, "destino")
	row, err := e.svc.Receive(ctx, to, e.ana, bytes.NewReader(export(t, ex, e.proj, e.ana)), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Confirm(ctx, to, e.ana, row.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	places := map[int]int{}
	for _, i := range lines[issuefile.Issue](t, export(t, ex, to, e.ana), issuefile.IssuesName) {
		if i.Parent == 1 {
			places[i.Position] = i.Number
		}
	}
	if got := []int{places[1], places[2], places[3]}; !slices.Equal(got, []int{4, 2, 3}) {
		t.Fatalf("orden en el destino: %v (%v)", got, places)
	}
}
