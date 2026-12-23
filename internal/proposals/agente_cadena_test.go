package proposals_test

import (
	"errors"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Un agente no quita de la cadena la propuesta de una persona, ni con la de abajo cerrada; la persona, sí. La suya la saca él.
func TestUnAgenteNoQuitaDeLaCadenaLoDeUnaPersona(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, q, p, bot, "contributor")
	low, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	high, err := svc.Create(ctx, p, ana, on(low.Number, "Encima", text("main.go", "package main\n// dos\n")))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, carmen, low.Number, proposals.ReasonManual, ""); err != nil {
		t.Fatal(err)
	}
	var e *proposals.Error
	if _, err := svc.Unstack(ctx, p, bot, high.Number, high.Rev); !errors.As(err, &e) || !e.Forbidden {
		t.Fatalf("un agente la quitó de la cadena: %v", err)
	}
	if now, err := svc.Get(ctx, p, high.Number); err != nil || now.Below != low.Number {
		t.Fatalf("salió de la cadena: %+v %v", now, err)
	}
	if free, err := svc.Unstack(ctx, p, ana, high.Number, high.Rev); err != nil || free.Below != 0 {
		t.Fatalf("una persona: %+v %v", free, err)
	}

	mine, err := svc.Create(ctx, p, bot, readme("del agente"))
	if err != nil {
		t.Fatal(err)
	}
	over, err := svc.Create(ctx, p, bot, on(mine.Number, "Encima la mía", text("main.go", "package main\n// tres\n")))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(ctx, p, carmen, mine.Number, proposals.ReasonManual, ""); err != nil {
		t.Fatal(err)
	}
	if free, err := svc.Unstack(ctx, p, bot, over.Number, over.Rev); err != nil || free.Below != 0 {
		t.Fatalf("la suya: %+v %v", free, err)
	}
}
