package conv_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
)

// Un agente solo resuelve o reabre los hilos que abrió él, tampoco como quien modera. Las personas, los de cualquiera.
func TestUnAgenteSoloResuelveSusHilos(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "1"}
	person := conv.User(e.ana.ID, "ana")
	bot := conv.Actor{Kind: "agent", UserID: &e.beto.ID, Name: "beto"}
	byPerson, err := e.svc.AddComment(ctx, sub, person, conv.CommentInput{Body: "falta algo"})
	if err != nil {
		t.Fatal(err)
	}
	byBot, err := e.svc.AddComment(ctx, sub, bot, conv.CommentInput{Body: "mira esto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, resolved := range []bool{true, false} {
		for _, c := range []context.Context{ctx, conv.WithModerator(ctx)} {
			if err := e.svc.SetResolved(c, byPerson.ID, resolved, bot); !errors.Is(err, conv.ErrNotYourThread) {
				t.Fatalf("hilo ajeno (resuelto=%v): %v", resolved, err)
			}
		}
		if err := e.svc.SetResolved(ctx, byPerson.ID, resolved, conv.Agent("beto")); !errors.Is(err, conv.ErrNotYourThread) {
			t.Fatalf("un agente sin cuenta (resuelto=%v): %v", resolved, err)
		}
		if err := e.svc.SetResolved(ctx, byBot.ID, resolved, bot); err != nil {
			t.Fatalf("el suyo (resuelto=%v): %v", resolved, err)
		}
		if err := e.svc.SetResolved(ctx, byBot.ID, resolved, person); err != nil {
			t.Fatalf("una persona (resuelto=%v): %v", resolved, err)
		}
	}
}
