package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

func TestReviewQueueAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	f.a.SetProposals(api.ProposalTools{Props: svc})

	const path = "/api/v1/user/review-queue"
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ := f.send("GET", path, "", ""); code != 401 {
		t.Fatalf("sin token: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", path+"?only=otra", ana, ""); code != 422 {
		t.Fatalf("only inventado: %d %v", code, o)
	}
	// Una revisión de un @N pedida a beto: le sale a él y a nadie más.
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_id, requested_by_name, note)
		VALUES ($1, 1, $2, 'user', $3, 'user', $4, $5, 'mira el borde')`, f.pub.ID, f.beto.Handle, f.beto.ID, f.ana.ID, f.ana.Handle); err != nil {
		t.Fatal(err)
	}
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.ProjectRead)
	code, o, _ := f.send("GET", path, beto, "")
	items, _ := o["items"].([]any)
	if code != 200 || len(items) != 1 {
		t.Fatalf("cola de beto: %d %v", code, o)
	}
	it := items[0].(map[string]any)
	if it["kind"] != "cambio" || it["change"] != float64(1) || it["requested_by"] != f.ana.Handle || it["note"] != "mira el borde" {
		t.Fatalf("fila: %v", it)
	}
	if code, o, _ := f.send("GET", path, ana, ""); code != 200 || len(o["items"].([]any)) != 0 {
		t.Fatalf("cola de ana: %d %v", code, o)
	}
}
