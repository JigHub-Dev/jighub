package web_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"jighub/internal/store"
)

// El Tronco filtra por lo que queda por revisar: un reparo saca el cambio de «sin revisar» y lo pone en «con reparos».
func TestTroncoPorEstadoDeRevision(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	const base = "/equipo/jig/tronco?q="
	expect(t, e.get(t, base+url.QueryEscape("revisión:sin-revisar")), http.StatusOK, "/equipo/jig/cambio/2")
	expect(t, e.get(t, base+url.QueryEscape("revisión:quizá")), http.StatusOK, "admite sin-revisar")

	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, "INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_name) VALUES ($1, 2, 'concern', 'user', 'ana')", p.ID); err != nil {
		t.Fatal(err)
	}
	in := func(state string) []int64 {
		t.Helper()
		txs, err := e.q.TrunkTxsByReview(ctx, store.TrunkTxsByReviewParams{ProjectID: p.ID, Upto: 3, Want: state, N: 10})
		if err != nil {
			t.Fatal(err)
		}
		return txs
	}
	if got := in("con-reparos"); !slices.Equal(got, []int64{2}) {
		t.Errorf("con reparos: %v", got)
	}
	if got := in("sin-revisar"); slices.Contains(got, 2) || !slices.Contains(got, 3) {
		t.Errorf("sin revisar: %v", got)
	}
}
