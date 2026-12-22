package proposals_test

import (
	"errors"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Un agente solo retira las peticiones de revisión que hizo él o le hicieron, y volver a pedir la de otra cuenta no la hace suya.
func TestUnAgenteNoRetiraPeticionesAjenas(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	agent := func(h string) store.User {
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleUserID: &ana.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	bot, otro := agent("robot"), agent("ayudante")
	pr, err := svc.Create(ctx, p, ana, readme("pedir revisión"))
	if err != nil {
		t.Fatal(err)
	}
	ask := func(by, to store.User) {
		if _, err := svc.AskReview(ctx, p, pr, by, to); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(why string) {
		t.Helper()
		if _, err := svc.DropReview(ctx, p, pr.Number, carmen.ID, authz.ActorOf(bot)); !errors.Is(err, proposals.ErrNotYourReviewRequest) {
			t.Fatalf("%s: %v", why, err)
		}
	}
	ask(ana, carmen)
	refused("la que pidió una persona")
	cs := conv.New(pool, q)
	cs.Register(svc.Kind())
	if _, err := cs.AddComment(ctx, proposals.Subject(svc.Project(ctx, p), pr.Number), conv.User(carmen.ID, "carmen"), conv.CommentInput{Body: "visto"}); err != nil {
		t.Fatal(err)
	}
	ask(bot, carmen) // ya contestada: queda pendiente otra vez, pero sigue siendo de ana
	refused("vuelta a pedir por el agente")

	ask(bot, otro)
	if ok, err := svc.DropReview(ctx, p, pr.Number, otro.ID, authz.ActorOf(bot)); err != nil || !ok {
		t.Fatalf("la que hizo él: %v %v", ok, err)
	}
	ask(ana, bot)
	if ok, err := svc.DropReview(ctx, p, pr.Number, bot.ID, authz.ActorOf(bot)); err != nil || !ok {
		t.Fatalf("la que le hicieron: %v %v", ok, err)
	}
	if ok, err := svc.DropReview(ctx, p, pr.Number, carmen.ID, authz.ActorOf(ana)); err != nil || !ok {
		t.Fatalf("una persona: %v %v", ok, err)
	}
}
