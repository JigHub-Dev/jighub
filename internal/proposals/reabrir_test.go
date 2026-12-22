package proposals_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Quién puede reabrir una propuesta cerrada (reabrir.go). carmen es dueño de la organización; ana y bea no tienen rol (proyecto
// público).

func (e *avisosEnv) propose(t *testing.T, by store.User, title string) proposals.Proposal {
	t.Helper()
	pr, err := e.svc.Create(e.ctx, e.p, by, proposals.Input{Title: title, Files: []proposals.FileInput{{Path: "docs/" + title + ".md", Content: []byte("x\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func (e *avisosEnv) closeAs(t *testing.T, by store.User, n int) {
	t.Helper()
	pr, err := e.svc.Get(e.ctx, e.p, n)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(e.ctx, e.p, by, n, e.svc.CloseReasonFor(e.ctx, by.ID, pr), ""); err != nil {
		t.Fatal(err)
	}
}

func (e *avisosEnv) reopen(by store.User, n int) error {
	return e.svc.Reopen(e.ctx, e.p, authz.ActorOf(by), n)
}

func (e *avisosEnv) state(t *testing.T, n int) string {
	t.Helper()
	pr, err := e.svc.Get(e.ctx, e.p, n)
	if err != nil {
		t.Fatal(err)
	}
	return pr.State
}

// refused comprueba que no se reabrió, con un error que se puede enseñar y que dice lo esperado.
func (e *avisosEnv) refused(t *testing.T, err error, n int, want string) {
	t.Helper()
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), want) {
		t.Fatalf("esperaba una negativa con %q: %v", want, err)
	}
	if st := e.state(t, n); st != proposals.StateClosed {
		t.Fatalf("la propuesta debía seguir cerrada: %s", st)
	}
}

func TestAuthorReopensWhatSheClosed(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.propose(t, e.ana, "mia")
	e.closeAs(t, e.ana, pr.Number)
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.CloseReason != proposals.ReasonAuthor {
		t.Fatalf("motivo: %+v", got)
	}
	e.refused(t, e.reopen(e.bea, pr.Number), pr.Number, "Solo la reabre quien la propuso")
	if err := e.reopen(e.ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	if st := e.state(t, pr.Number); st != proposals.StateOpen {
		t.Fatalf("estado: %s", st)
	}
	if err := e.reopen(e.ana, pr.Number); !proposals.IsUserError(err) {
		t.Fatalf("una abierta no se reabre: %v", err)
	}
}

func TestAuthorReopensStale(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.propose(t, e.ana, "quieta")
	e.ago(t, pr.Number, 31)
	if _, _, err := e.svc.CloseStale(e.ctx, e.p); err != nil {
		t.Fatal(err)
	}
	e.notice(t, pr.Number, 14)
	if _, c, err := e.svc.CloseStale(e.ctx, e.p); err != nil || c != 1 {
		t.Fatalf("no se cerró sola: %d %v", c, err)
	}
	if in := e.inbox(t, e.ana); !strings.Contains(in[0].Body, "Puedes reabrirla") {
		t.Fatalf("aviso del cierre: %+v", in[0])
	}
	if err := e.reopen(e.ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	if st := e.state(t, pr.Number); st != proposals.StateOpen {
		t.Fatalf("estado: %s", st)
	}
}

func TestAuthorCannotReopenWhatAMaintainerClosed(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.propose(t, e.ana, "no")
	e.closeAs(t, e.owner, pr.Number)
	e.refused(t, e.reopen(e.ana, pr.Number), pr.Number, "quien puede unir")
	if err := e.reopen(e.owner, pr.Number); err != nil {
		t.Fatal(err)
	}
}

func TestReopenNeedsAccess(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.propose(t, e.ana, "fuera")
	e.closeAs(t, e.ana, pr.Number)
	private := e.p
	private.Visibility = "private"
	err := e.svc.Reopen(e.ctx, private, authz.ActorOf(e.ana), pr.Number)
	e.refused(t, err, pr.Number, "ya no tienes acceso")
}

func TestReopenRespectsQuotaAndBlock(t *testing.T) {
	e := newAvisosEnv(t)
	pr := e.propose(t, e.ana, "primera")
	e.closeAs(t, e.ana, pr.Number)
	for i := 0; i < proposals.MaxOpenFallback; i++ {
		e.propose(t, e.ana, fmt.Sprintf("otra-%d", i))
	}
	e.refused(t, e.reopen(e.ana, pr.Number), pr.Number, "el cupo es")
	// Quien puede unir la reabre igual: es su decisión.
	if err := e.reopen(e.owner, pr.Number); err != nil {
		t.Fatal(err)
	}

	mine := e.propose(t, e.bea, "de-bea")
	e.closeAs(t, e.bea, mine.Number)
	com := community.New(e.pool, e.q)
	e.svc.SetCommunity(com)
	if err := com.BlockInProject(e.ctx, e.owner, e.p.ID, e.bea, "spam"); err != nil {
		t.Fatal(err)
	}
	e.refused(t, e.reopen(e.bea, mine.Number), mine.Number, "No puedes proponer")
}

// Ataque: reabrir varias a la vez con el cupo de abiertas casi lleno. El cupo se cuenta otra vez al guardar, con candado.
func TestAttackConcurrentReopensKeepOpenCap(t *testing.T) {
	e := newAvisosEnv(t)
	const atOnce = 3
	var closed []int
	for i := range atOnce {
		pr := e.propose(t, e.ana, fmt.Sprintf("cerrada-%d", i))
		e.closeAs(t, e.ana, pr.Number)
		closed = append(closed, pr.Number)
	}
	for i := range proposals.MaxOpenFallback - 1 {
		e.propose(t, e.ana, fmt.Sprintf("abierta-%d", i))
	}
	done := make(chan error, atOnce)
	for _, n := range closed {
		go func() { done <- e.reopen(e.ana, n) }()
	}
	opened := 0
	for range atOnce {
		if err := <-done; err == nil {
			opened++
		} else if !proposals.IsUserError(err) {
			t.Fatal(err)
		}
	}
	if opened != 1 {
		t.Fatalf("quedaba hueco para una y se reabrieron %d", opened)
	}
}

func TestResponsibleReopensForTheAgent(t *testing.T) {
	e := newAvisosEnv(t)
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "claude-ana", DisplayName: "claude-ana", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	pr := e.propose(t, bot, "del-agente")
	// Cerrarla por el agente cuenta como cerrarla él: la reabren el responsable y el agente.
	e.closeAs(t, e.ana, pr.Number)
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.CloseReason != proposals.ReasonAuthor || got.ClosedBy != "ana" {
		t.Fatalf("cerrada por el responsable: %+v", got)
	}
	e.refused(t, e.reopen(e.bea, pr.Number), pr.Number, "Solo la reabre quien la propuso")
	if err := e.reopen(e.ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	e.closeAs(t, bot, pr.Number)
	if err := e.reopen(e.ana, pr.Number); err != nil {
		t.Fatal(err)
	}
	e.closeAs(t, e.owner, pr.Number)
	e.refused(t, e.reopen(e.ana, pr.Number), pr.Number, "quien puede unir")
	e.refused(t, e.reopen(bot, pr.Number), pr.Number, "quien puede unir")
}
