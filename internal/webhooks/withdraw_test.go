package webhooks_test

import (
	"strings"
	"testing"

	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Un reenvío o el historial de entregas no conservan el texto de un comentario borrado después de emitirse.
func TestReenvioDeUnComentarioBorradoVaSinTexto(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "ci", URL: r.srv.URL, Events: []string{webhooks.CommentCreated}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.q.InsertComment(e.ctx, store.InsertCommentParams{ProjectID: e.p.ID, SubjectKind: "issue", SubjectKey: "1", Role: "comment", AuthorKind: "agent", AuthorName: "robot", Body: "zzsecreto"})
	if err != nil {
		t.Fatal(err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.CommentCreated, Data: map[string]any{"comment_id": c.ID.String(), "body": "zzsecreto"}})
	if r.count() != 1 || !strings.Contains(string(r.hits[0].body), "zzsecreto") {
		t.Fatalf("la primera entrega lleva el texto: %d", r.count())
	}
	by := "robot"
	if _, err := e.q.SoftDeleteComment(e.ctx, store.SoftDeleteCommentParams{ID: c.ID, DeletedBy: &by}); err != nil {
		t.Fatal(err)
	}
	list, _, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10)
	if err != nil || len(list) != 1 || strings.Contains(string(list[0].Payload), "zzsecreto") {
		t.Fatalf("el historial de entregas: %v", err)
	}
	if _, err := e.s.Redeliver(e.ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if r.count() != 2 || strings.Contains(string(r.hits[1].body), "zzsecreto") {
		t.Fatalf("el reenvío va sin texto: %d", r.count())
	}
}

// Lo que se guardó antes de editar un comentario no vuelve a salir: ni en el historial de entregas ni al reenviar.
func TestReenvioDeUnComentarioEditadoVaSinTexto(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "ci", URL: r.srv.URL, Events: []string{webhooks.CommentCreated}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.q.InsertComment(e.ctx, store.InsertCommentParams{ProjectID: e.p.ID, SubjectKind: "issue", SubjectKey: "1", Role: "comment", AuthorKind: "agent", AuthorName: "robot", Body: "zzantes"})
	if err != nil {
		t.Fatal(err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.CommentCreated, Data: map[string]any{"comment_id": c.ID.String(), "body": "zzantes"}})
	if _, err := e.q.UpdateCommentBody(e.ctx, store.UpdateCommentBodyParams{ID: c.ID, Body: "después"}); err != nil {
		t.Fatal(err)
	}
	list, _, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10)
	if err != nil || len(list) != 1 || strings.Contains(string(list[0].Payload), "zzantes") {
		t.Fatalf("el historial de entregas: %v", err)
	}
	if _, err := e.s.Redeliver(e.ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if r.count() != 2 || strings.Contains(string(r.hits[1].body), "zzantes") {
		t.Fatalf("el reenvío va sin texto: %d", r.count())
	}
}

// Un intento que estaba en vuelo cuando el comentario se eliminó no guarda lo que el receptor repite en su respuesta.
func TestUnIntentoEnVueloNoGuardaElTextoEliminado(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "ci", URL: r.srv.URL, Events: []string{webhooks.CommentCreated}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.q.InsertComment(e.ctx, store.InsertCommentParams{ProjectID: e.p.ID, SubjectKind: "issue", SubjectKey: "1", Role: "comment", AuthorKind: "agent", AuthorName: "robot", Body: "zzsecreto"})
	if err != nil {
		t.Fatal(err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.CommentCreated, Data: map[string]any{"comment_id": c.ID.String(), "body": "zzsecreto"}})
	if err := e.q.ScrubCommentDeliveries(e.ctx, store.ScrubCommentDeliveriesParams{ProjectID: e.p.ID, CommentID: c.ID}); err != nil {
		t.Fatal(err)
	}
	list, _, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("la entrega: %v", err)
	}
	if err := e.q.RecordDeliveryAttempt(e.ctx, store.RecordDeliveryAttemptParams{ID: list[0].ID, State: "delivered", ResponseExcerpt: "eco: zzsecreto", Entry: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if list, _, err = e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10); err != nil || len(list) != 1 || list[0].ResponseExcerpt != "" {
		t.Fatalf("la respuesta se guardó: %v", err)
	}
}
