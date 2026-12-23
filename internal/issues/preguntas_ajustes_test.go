package issues_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"jighub/internal/issues"
)

func TestPlazoYTopesDePreguntasDelProyecto(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if got, err := e.svc.QuestionLimits(ctx, e.cp); err != nil || got != issues.DefaultQuestionLimits() {
		t.Fatalf("sin tocar: %+v %v", got, err)
	}
	for name, change := range map[string]func(*issues.QuestionLimits){
		"sin plazo":         func(l *issues.QuestionLimits) { l.Hours = 0 },
		"más de 30 días":    func(l *issues.QuestionLimits) { l.Hours = issues.QuestionMaxHours + 1 },
		"cero por agente":   func(l *issues.QuestionLimits) { l.PerAgent = 0 },
		"más de lo listado": func(l *issues.QuestionLimits) { l.PerProject = issues.QuestionMaxWaiting + 1 },
	} {
		l := issues.DefaultQuestionLimits()
		change(&l)
		if err := e.svc.SetQuestionLimits(ctx, e.cp, l); !errors.Is(err, issues.ErrQuestionSettings) {
			t.Errorf("%s: %v", name, err)
		}
	}
	l := issues.QuestionLimits{Hours: 2, PerAgent: 1, PerOwner: 20, PerProject: 100, PerDayOwner: 100}
	if err := e.svc.SetQuestionLimits(ctx, e.cp, l); err != nil {
		t.Fatal(err)
	}
	x := e.ask(t, "uno", issues.AskInput{Text: "¿?"})
	if d := x.ExpiresAt.Sub(x.CreatedAt); d != 2*time.Hour {
		t.Errorf("plazo: %v", d)
	}
	if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), issues.AskInput{Text: "¿otra?"}); !errors.Is(err, issues.ErrQuestionLimit) {
		t.Errorf("tope por agente: %v", err)
	}
}
