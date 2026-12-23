package proposals_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Como el «auto-merge» de GitHub: se puede dejar pedida sin el visto bueno, y en verde sigue esperando hasta tenerlo.
func TestUnirCuandoPaseEsperaElVistoBueno(t *testing.T) {
	e := newAutoEnv(t)
	if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.diego, proposals.ReviewSettings{Required: true}); err != nil {
		t.Fatal(err)
	}
	eva, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, e.queries(), e.p, eva, "maintainer")
	e.mustAsk()
	e.green(2)
	e.mustRun()
	if !e.asked() || len(e.tj.grafts) != 0 {
		t.Fatalf("sin visto bueno espera: %d injertos", len(e.tj.grafts))
	}
	if _, err := e.svc.SubmitVerdict(e.ctx, e.p, eva, e.pr.Number, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictApprove, Actor: authz.ActorOf(eva)}); err != nil {
		t.Fatal(err)
	}
	e.mustRun()
	if pr := e.now(); pr.State != proposals.StateMerged || len(e.tj.grafts) != 1 {
		t.Fatalf("con visto bueno y verde se une: %s, %d injertos", pr.State, len(e.tj.grafts))
	}
}

// Retenida por una zona, la unión pedida «cuando pase» vuelve a contar los vistos buenos al aprobarla: retirado el que la dejó
// entrar, no entra.
func TestAprobarZonaDeUnirCuandoPaseSinElVistoBueno(t *testing.T) {
	e := newAutoEnv(t)
	e.require(false)
	e.mustReview(e.carmen, 1, proposals.VerdictApprove, "")
	e.mustAsk()
	e.green(2)
	e.tj.holdBy = "A7"
	e.mustRun()
	if pr := e.now(); pr.PendingApproval != "A7" {
		t.Fatalf("retenida: %+v", pr)
	}
	if err := e.svc.WithdrawVerdict(e.ctx, e.p, e.carmen, e.pr.Number); err != nil {
		t.Fatal(err)
	}
	e.refused("Falta el visto bueno")
}
