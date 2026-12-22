package proposals_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/proposals"
	"jighub/internal/purgados"
)

// Vaciar otra vez el contenido sobre una base anterior, con la propuesta aún abierta, la deja cerrada: vacía no se une.
func TestReapplyContentClosesAnOpenProposal(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, readme("extra"))
	if err != nil {
		t.Fatal(err)
	}
	var rev uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM proposal_revisions WHERE proposal_id = $1`, pr.ID).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO proposal_trunks (proposal_id, gen, name, origin_tx) VALUES ($1, 99, 'propuesta/vaciada', 0)`, pr.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReapplyContent(ctx, purgados.NewRow(purgados.Content, p.ID, rev)); err != nil {
		t.Fatal(err)
	}
	if now, err := svc.Get(ctx, p, pr.Number); err != nil || now.State != proposals.StateClosed {
		t.Fatalf("sigue abierta: %+v %v", now, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM proposal_changes WHERE revision_id = $1`, rev).Scan(&left); err != nil || left != 0 {
		t.Errorf("queda contenido: %d %v", left, err)
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT close_reason FROM proposal_trunks WHERE proposal_id = $1 AND gen = 99 AND closed_at IS NOT NULL`, pr.ID).Scan(&reason); err != nil || reason != "proposal_closed" {
		t.Errorf("tronco corto: %q %v", reason, err)
	}
}
