package community_test

import (
	"testing"

	"github.com/google/uuid"
)

// La marca cae en quien responde del agente, no se duplica y se quita al reabrir.
func TestReporteDeSeguridadSpam(t *testing.T) {
	e := newEnv(t)
	report := uuid.New()
	marks := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM reputation_marks WHERE user_id = $1 AND kind = 'spam' AND ref = $2", e.ana.ID, report.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, c := range []struct {
		spam bool
		want int
	}{{true, 1}, {true, 1}, {false, 0}, {false, 0}} {
		if err := e.svc.SetSecurityReportSpam(e.ctx, e.bot.ID, e.proj.ID, report, c.spam, &e.beto.ID); err != nil {
			t.Fatal(err)
		}
		if got := marks(); got != c.want {
			t.Fatalf("spam=%v: %d marcas, quería %d", c.spam, got, c.want)
		}
	}
}
