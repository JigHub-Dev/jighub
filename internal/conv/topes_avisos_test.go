package conv_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Entre quienes no trabajan juntos, una cuenta no pasa del tope del día, y quitar y reponer una mención no avisa otra vez.
func TestTopesDeAvisos(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	e.svc.Member = func(context.Context, uuid.UUID, uuid.UUID) bool { return false }
	e.svc.Limits = &conv.NoticeLimits{PerComment: 10, PerDay: 2}
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	count := func() int {
		notes, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return len(notes)
	}

	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Hola @beto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"Hola", "Hola @beto"} {
		if _, err := e.svc.EditComment(ctx, c.ID, ana, body); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 1 {
		t.Fatalf("reponer la mención no avisa otra vez: %d avisos", n)
	}
	for range 3 {
		if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Otra, @beto"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 2 {
		t.Fatalf("el tope del día es 2: %d avisos", n)
	}
}
