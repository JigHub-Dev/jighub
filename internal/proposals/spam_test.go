package proposals_test

import (
	"testing"

	"jighub/internal/community"
	"jighub/internal/proposals"
)

// Cerrar como spam es de quien mantiene, marca a quien responde y se deshace al reabrir.
func TestCerrarComoSpam(t *testing.T) {
	e := newAvisosEnv(t)
	e.svc.SetCommunity(community.New(e.pool, e.q))
	pr := e.propose(t, e.ana, "ruido")
	marks := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM reputation_marks WHERE user_id = $1 AND kind = 'propuesta-spam'", e.ana.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := e.svc.CloseAsSpam(e.ctx, e.p, e.bea, pr.Number, ""); err == nil {
		t.Fatal("sin permiso no se marca")
	}
	if st := e.state(t, pr.Number); st != proposals.StateOpen || marks() != 0 {
		t.Fatalf("no debía cambiar nada: %s, %d marcas", st, marks())
	}
	if err := e.svc.CloseAsSpam(e.ctx, e.p, e.owner, pr.Number, ""); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Get(e.ctx, e.p, pr.Number)
	if err != nil || got.State != proposals.StateClosed || got.CloseReason != proposals.ReasonSpam {
		t.Fatalf("cerrada como spam: %+v %v", got, err)
	}
	if marks() != 1 {
		t.Fatalf("marcas: %d", marks())
	}
	e.refused(t, e.reopen(e.ana, pr.Number), pr.Number, "Se cerró como spam")
	if err := e.reopen(e.owner, pr.Number); err != nil {
		t.Fatal(err)
	}
	if st := e.state(t, pr.Number); st != proposals.StateOpen || marks() != 0 {
		t.Fatalf("reabierta: %s, %d marcas", st, marks())
	}
}
