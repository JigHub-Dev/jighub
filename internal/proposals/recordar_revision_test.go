package proposals_test

import (
	"errors"
	"testing"

	"jighub/internal/proposals"
)

// El recordatorio está apagado si el proyecto no lo pide, lo enciende solo una persona y no sale antes de cumplirse el plazo.
func TestRecordarRevisionesPendientes(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.md": "uno\n"}, nil)
	if days, err := e.svc.ReviewReminderDays(e.ctx, e.p); err != nil || days != 0 {
		t.Fatalf("de partida va apagado: %d %v", days, err)
	}
	agent := e.carmen
	agent.Kind = "agent"
	if err := e.svc.SetReviewReminderDays(e.ctx, e.p, agent, 3); !errors.Is(err, proposals.ErrAgentReminderRule) {
		t.Fatalf("un agente no lo cambia: %v", err)
	}
	if err := e.svc.SetReviewReminderDays(e.ctx, e.p, e.carmen, proposals.MaxReminderDays+1); err == nil {
		t.Fatal("un plazo fuera de rango debe rechazarse")
	}
	if err := e.svc.SetReviewReminderDays(e.ctx, e.p, e.carmen, 3); err != nil {
		t.Fatal(err)
	}
	if days, err := e.svc.ReviewReminderDays(e.ctx, e.p); err != nil || days != 3 {
		t.Fatalf("guardado: %d %v", days, err)
	}
	e.propose("Recién pedida", map[string]string{"a.md": "dos\n"})
	if n, err := e.svc.RemindPendingReviews(e.ctx); err != nil || n != 0 {
		t.Fatalf("recién abierta no se recuerda: %d %v", n, err)
	}
}
