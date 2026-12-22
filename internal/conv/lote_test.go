package conv_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/store"
)

func lineIn(body string) conv.CommentInput {
	return conv.CommentInput{Body: body, Anchor: &conv.Anchor{Tx: 3, Path: "a.go", Side: "new", Line: 1}, Pending: true}
}

func eventsOf(t *testing.T, c conv.Conversation, kind string) []conv.Event {
	t.Helper()
	var out []conv.Event
	for _, e := range c.Entries {
		if e.Event != nil && e.Event.Kind == kind {
			out = append(out, *e.Event)
		}
	}
	return out
}

// Un pendiente solo existe para su autor: no sale en ninguna lectura de otra persona, no avisa, no deja referencias.
func TestPendingIsInvisibleToOthers(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")

	c, err := e.svc.AddComment(ctx, sub, ana, lineIn("Mira @4, @beto: ¿y si falla?"))
	if err != nil {
		t.Fatal(err)
	}
	if c.PendingBy == nil || *c.PendingBy != e.ana.ID {
		t.Fatalf("pending_by = %v", c.PendingBy)
	}

	own, err := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(own.Lines) != 1 || !own.Lines[0].Root.Pending || own.Pending != 1 || own.Count != 0 || own.OpenLines != 0 || len(own.Entries) != 0 {
		t.Fatalf("lo que ve su autor: %+v", own)
	}
	for who, v := range map[string]conv.Viewer{"beto": {UserID: &e.beto.ID}, "admin": {UserID: &e.beto.ID, Admin: true, Moderator: true}, "anónimo": {}} {
		got, err := e.svc.Load(ctx, sub, v)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Lines) != 0 || got.Count != 0 || got.Pending != 0 || len(got.Entries) != 0 {
			t.Fatalf("%s no debe ver pendientes: %+v", who, got)
		}
	}
	// sin avisos, sin referencias entrantes, sin cuenta en las listas, sin suscripción
	if n, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10}); len(n) != 0 {
		t.Fatalf("un pendiente no avisa: %+v", n)
	}
	back, _ := e.svc.Load(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "4"}, conv.Viewer{})
	if len(back.Entries) != 0 {
		t.Fatalf("un pendiente no deja referencias: %+v", back.Entries)
	}
	if counts, _ := e.svc.Counts(ctx, e.proj, "land", []string{"3"}); counts["3"] != 0 {
		t.Fatalf("Counts cuenta un pendiente: %v", counts)
	}
	if st, _ := e.svc.SubscriptionOf(ctx, sub, e.ana.ID); st == conv.SubSubscribed {
		t.Fatal("un pendiente no suscribe todavía")
	}

	// nadie más puede tocarlo
	if _, err := e.svc.EditComment(ctx, c.ID, beto, "mío ahora"); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("editar un pendiente ajeno: %v", err)
	}
	if err := e.svc.DeleteComment(ctx, c.ID, beto); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("borrar un pendiente ajeno: %v", err)
	}
	if err := e.svc.SetResolved(ctx, c.ID, true, beto); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("resolver un pendiente: %v", err)
	}
	if _, err := e.svc.ToggleReaction(ctx, c.ID, e.beto.ID, "+1"); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("reaccionar a un pendiente: %v", err)
	}
	if _, err := e.svc.ToggleReaction(ctx, c.ID, e.ana.ID, "+1"); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("ni su autor reacciona a su pendiente: %v", err)
	}
	if _, _, err := e.svc.HideComment(ctx, c.ID, beto, conv.HideReasons[0].Key); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("moderar un pendiente: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "respuesta", ThreadID: &c.ID}); !errors.Is(err, conv.ErrBadThread) {
		t.Fatalf("responder a un pendiente: %v", err)
	}
}

func TestPendingRules(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	root, _ := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "hilo", Anchor: &conv.Anchor{Tx: 3, Path: "a.go", Side: "new", Line: 1}})

	if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "sin línea", Pending: true}); !errors.Is(err, conv.ErrBadPending) {
		t.Fatalf("pendiente sin línea: %v", err)
	}
	r := lineIn("respuesta")
	r.ThreadID = &root.ID
	if _, err := e.svc.AddComment(ctx, sub, ana, r); !errors.Is(err, conv.ErrBadPending) {
		t.Fatalf("pendiente como respuesta: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, sub, conv.Agent("robot"), lineIn("x")); !errors.Is(err, conv.ErrBadPending) {
		t.Fatalf("un agente sin cuenta no tiene lote: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "issue", Key: "1"}, ana, lineIn("x")); err == nil {
		t.Fatal("solo los cambios admiten lote")
	}
}

func TestPendingEditDeleteDiscard(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")

	a, _ := e.svc.AddComment(ctx, sub, ana, lineIn("uno"))
	b, _ := e.svc.AddComment(ctx, sub, ana, lineIn("dos"))
	if _, err := e.svc.AddComment(ctx, sub, ana, lineIn("tres")); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.svc.PendingCount(ctx, sub, e.ana.ID); n != 3 {
		t.Fatalf("pendientes = %d", n)
	}
	// editar un pendiente no deja historial
	if _, err := e.svc.EditComment(ctx, a.ID, ana, "uno corregido"); err != nil {
		t.Fatal(err)
	}
	if hist, _ := e.q.ListRevisions(ctx, a.ID); len(hist) != 0 {
		t.Fatalf("un borrador no deja historial: %d", len(hist))
	}
	got, _ := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.ana.ID})
	if got.Lines[0].Root.Raw != "uno corregido" || got.Pending != 3 {
		t.Fatalf("editado: %+v", got.Lines[0].Root)
	}
	// borrar un pendiente lo quita del todo
	if err := e.svc.DeleteComment(ctx, b.ID, ana); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.GetComment(ctx, b.ID); err == nil {
		t.Fatal("el pendiente borrado no debe quedar en la base")
	}
	// descartar el resto
	if n, err := e.svc.DiscardPending(ctx, sub, e.ana.ID); err != nil || n != 2 {
		t.Fatalf("descartar: %d %v", n, err)
	}
	got, _ = e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.ana.ID})
	if got.Pending != 0 || len(got.Lines) != 0 {
		t.Fatalf("tras descartar: %+v", got)
	}
}

// Al enviar, todo se publica de golpe: un evento con el número, avisos de menciones recién entonces, referencias y suscripción.
func TestPublishPending(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")

	if n, err := e.svc.PublishPending(ctx, sub, ana, conv.Batch{State: "comment"}); err != nil || n != 0 {
		t.Fatalf("sin pendientes: %d %v", n, err)
	}
	if _, err := e.svc.AddComment(ctx, sub, ana, lineIn("Mira @4, @beto")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, sub, ana, lineIn("segundo @beto")); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.PublishPending(ctx, sub, ana, conv.Batch{State: "comment", Body: "Dos dudas"})
	if err != nil || n != 2 {
		t.Fatalf("publicar: %d %v", n, err)
	}
	if again, _ := e.svc.PublishPending(ctx, sub, ana, conv.Batch{State: "comment"}); again != 0 {
		t.Fatalf("un segundo envío no publica nada: %d", again)
	}

	got, _ := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.beto.ID})
	if len(got.Lines) != 2 || got.Count != 2 || got.OpenLines != 2 || got.Lines[0].Root.Pending {
		t.Fatalf("lo que ve beto: %+v", got)
	}
	evs := eventsOf(t, got, "review_submitted")
	if len(evs) != 1 || evs[0].Data["count"] != float64(2) || evs[0].Data["body"] != "Dos dudas" || evs[0].Actor.Name != "ana" {
		t.Fatalf("eventos: %+v", evs)
	}
	if notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10}); len(notes) != 2 || notes[0].Kind != "mention" {
		t.Fatalf("avisos de beto tras enviar: %+v", notes)
	}
	back, _ := e.svc.Load(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "4"}, conv.Viewer{})
	if len(back.Entries) != 1 || back.Entries[0].Back == nil {
		t.Fatalf("referencia entrante de @4: %+v", back.Entries)
	}
	if counts, _ := e.svc.Counts(ctx, e.proj, "land", []string{"3"}); counts["3"] != 2 {
		t.Fatalf("Counts: %v", counts)
	}
	// ya publicado, se comporta como un comentario normal
	if _, err := e.svc.ToggleReaction(ctx, got.Lines[0].Root.ID, e.beto.ID, "+1"); err != nil {
		t.Fatal(err)
	}
}

// Los pendientes de una persona no se mezclan con los de otra ni con otro cambio.
func TestPublishPendingIsPerPersonAndChange(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	s3 := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	s4 := conv.Subject{Project: e.proj, Kind: "land", Key: "4"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	_, _ = e.svc.AddComment(ctx, s3, ana, lineIn("de ana en @3"))
	_, _ = e.svc.AddComment(ctx, s4, ana, lineIn("de ana en @4"))
	_, _ = e.svc.AddComment(ctx, s3, beto, lineIn("de beto en @3"))

	if n, _ := e.svc.PublishPending(ctx, s3, ana, conv.Batch{State: "comment"}); n != 1 {
		t.Fatalf("ana publica solo lo suyo en @3: %d", n)
	}
	if n, _ := e.svc.PendingCount(ctx, s4, e.ana.ID); n != 1 {
		t.Fatalf("lo de @4 sigue pendiente: %d", n)
	}
	if n, _ := e.svc.PendingCount(ctx, s3, e.beto.ID); n != 1 {
		t.Fatalf("lo de beto sigue pendiente: %d", n)
	}
	// un hilo bloqueado frena el envío
	if err := e.svc.LockSubject(ctx, s4, ana, conv.LockReasons[0].Key); err != nil {
		t.Fatal(err)
	} else {
		if _, err := e.svc.PublishPending(ctx, s4, ana, conv.Batch{State: "comment"}); !errors.Is(err, conv.ErrLocked) {
			t.Fatalf("envío en un hilo bloqueado: %v", err)
		}
	}
}
