package issues_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestParentLearnsWhenItsLastSubIssueCloses(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 3)
	for _, n := range []int{2, 3} {
		if err := e.svc.SetParent(ctx, e.cp, n, ana, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(eventKinds(t, e, 1), issues.NoticeSubsDone) {
		t.Fatal("aún queda el #3 abierto")
	}
	if err := e.svc.Close(ctx, e.cp, 3, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(eventKinds(t, e, 1), issues.NoticeSubsDone) {
		t.Fatalf("sin evento en el padre: %v", eventKinds(t, e, 1))
	}
	if q := issues.ParseQuery("hijos:hechos"); q.Children != "hechos" || q.String() != "hijos:hechos" {
		t.Fatalf("calificador: %+v", q)
	}
}

// Quien abrió el padre (quien repartió el trabajo) se entera aunque no lo tenga asignado; quien cierra, no.
func TestParentAuthorLearnsWhenItsPlanIsDone(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, 2)
	if err := e.svc.SetParent(ctx, e.cp, 2, ana, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, 2, conv.User(e.bot.ID, "robot"), issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	var told int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM conv_notices WHERE kind = 'subs_done' AND recipient_user_id = $1", e.ana.ID).Scan(&told); err != nil {
		t.Fatal(err)
	}
	if told != 1 {
		t.Fatalf("a quien abrió el padre: %d avisos", told)
	}
}
