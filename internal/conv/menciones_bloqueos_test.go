package conv_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Una cuenta bloqueada por otra puede mencionarla (el texto no cambia), pero a quien bloqueó no le llega el aviso. El bloqueo es de un
// sentido: quien bloqueó sí puede mencionar a la otra y a ella sí le llega.
func TestMentionsRespectUserBlocks(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	if err := e.q.BlockUser(ctx, store.BlockUserParams{BlockerID: e.beto.ID, BlockedID: e.ana.ID}); err != nil {
		t.Fatal(err)
	}

	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Hola @beto, ¿lo miras?"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Body, "@beto") {
		t.Fatalf("el texto del comentario no cambia: %q", c.Body)
	}
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
	if len(notes) != 0 {
		t.Fatalf("beto bloqueó a ana: no recibe su mención, tiene %+v", notes)
	}

	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "Respondo, @ana"}); err != nil {
		t.Fatal(err)
	}
	notes, _ = e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10})
	if len(notes) != 1 || notes[0].FromName != "beto" {
		t.Fatalf("ana no bloqueó a beto: recibe su mención, tiene %+v", notes)
	}
}

// Una mención a quien no puede leer el proyecto no le avisa ni le suscribe: el aviso lleva un extracto del texto.
func TestMencionASinLectura(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	e.svc.CanUserRead = func(_ context.Context, userID, _ uuid.UUID) bool { return userID != e.beto.ID }
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Secreto, @beto"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Notify(ctx, sub, &e.beto.ID, "", "review", ana, "secreto"); err != nil {
		t.Fatal(err)
	}
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
	if len(notes) != 0 {
		t.Fatalf("beto no lee el proyecto: sin avisos, tiene %+v", notes)
	}
}

// Una respuesta que además menciona a quien abrió el hilo le avisa una sola vez, y quien bloqueó a una cuenta no recibe sus respuestas.
func TestRespuestaAvisaUnaVezYRespetaElBloqueo(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Abro el hilo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "Sí, @ana", ThreadID: &c.ID}); err != nil {
		t.Fatal(err)
	}
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10})
	if len(notes) != 1 || notes[0].Kind != "mention" {
		t.Fatalf("una respuesta con mención avisa una vez: %+v", notes)
	}
	if err := e.q.BlockUser(ctx, store.BlockUserParams{BlockerID: e.ana.ID, BlockedID: e.beto.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "Otra cosa", ThreadID: &c.ID}); err != nil {
		t.Fatal(err)
	}
	if notes, _ = e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10}); len(notes) != 1 {
		t.Fatalf("ana bloqueó a beto: no recibe su respuesta, tiene %+v", notes)
	}
}

// El tope de la lista no deja fuera lo pendiente por detrás de lo ya leído.
func TestLoNoLeidoVaPrimeroEnLosAvisos(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for _, key := range []string{"1", "2"} {
		if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &e.ana.ID, ProjectID: e.proj.ID, Kind: "mention", SubjectKind: "land", SubjectKey: key, FromName: "beto"}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10})
	if err != nil || len(all) != 2 {
		t.Fatalf("avisos: %+v (%v)", all, err)
	}
	if err := e.q.MarkNoticeRead(ctx, store.MarkNoticeReadParams{ID: all[0].ID, RecipientUserID: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	got, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 1})
	if err != nil || len(got) != 1 || got[0].ID != all[1].ID {
		t.Fatalf("lo no leído queda tras el tope: %+v (%v)", got, err)
	}
}

// Silenciar a un agente calla sus revisiones; las menciones, lo que pide aprobación y las respuestas a lo tuyo llegan.
func TestAgenteSilenciadoYSusExcepciones(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	bot := conv.Actor{Kind: "agent", Name: "bot"}
	if err := e.q.MuteAgent(ctx, store.MuteAgentParams{UserID: e.beto.ID, Agent: "bot"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"review", "review_ok", "reply", "mention"} {
		if err := e.svc.Notify(ctx, sub, &e.beto.ID, "", kind, bot, "x"); err != nil {
			t.Fatal(err)
		}
	}
	notes, err := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
	if err != nil || len(notes) != 2 {
		t.Fatalf("llegan la respuesta y la mención: %+v %v", notes, err)
	}
	for _, n := range notes {
		if n.Kind == "review" || n.Kind == "review_ok" {
			t.Fatalf("una revisión de un silenciado no avisa: %+v", n)
		}
	}
}
