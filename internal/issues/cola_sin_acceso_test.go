package issues_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func TestQueueIgnoresAnAssigneeWithoutAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	e.queued(t, 1)
	if err := e.svc.Assign(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), "bea"); err != nil {
		t.Fatal(err)
	}
	reads := true
	e.svc.QueueAccess = func(_ context.Context, user, _ uuid.UUID) (bool, bool) {
		ok := user != bea.ID || reads
		return ok, ok
	}
	if got := e.take(t, "uno"); got != nil {
		t.Fatalf("se dio un issue asignado a quien sí tiene acceso: #%d", got.Issue.Number)
	}

	reads = false
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || items[0].Others != "" || !slices.Equal(items[0].NoAccess, []string{"bea"}) || items[0].Waiting() != "" {
		t.Fatalf("cola = %+v %v", items, err)
	}
	if got := e.take(t, "uno"); got == nil || got.Issue.Number != 1 {
		t.Fatalf("no se dio: %+v", got)
	}
	// La asignación de la persona sigue puesta.
	i, err := e.svc.Load(ctx, e.cp, 1)
	if err != nil || !slices.ContainsFunc(i.Assignees, func(a issues.Assignee) bool { return a.Name == "bea" }) {
		t.Fatalf("asignados = %+v %v", i.Assignees, err)
	}
}

func TestQueueIgnoresTheQuestionOfSomeoneWhoCannotWorkThere(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	if got := e.take(t, "uno"); got == nil {
		t.Fatal("no se dio")
	}
	if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), issues.AskInput{Text: "¿Cuál uso?", Issue: 1, Blocked: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: "nada"}, "falta un dato"); err != nil {
		t.Fatal(err)
	}
	works := true
	e.svc.QueueAccess = func(context.Context, uuid.UUID, uuid.UUID) (bool, bool) { return true, works }
	if got := e.take(t, "dos"); got != nil {
		t.Fatalf("se dio con la pregunta esperando: #%d", got.Issue.Number)
	}
	works = false
	if got := e.take(t, "dos"); got == nil || got.Issue.Number != 1 {
		t.Fatalf("no se dio: %+v", got)
	}
}
