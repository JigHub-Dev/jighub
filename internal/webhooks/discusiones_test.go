package webhooks_test

import (
	"context"
	"encoding/json"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/webhooks"

	"github.com/google/uuid"
)

// Abrir una discusión, marcar la respuesta de una pregunta y quitarla avisan; de una oculta no sale nada.
func TestEventosDeDiscusion(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "d", URL: r.srv.URL, Events: []string{webhooks.DiscussionCreated, webhooks.DiscussionAnswered, webhooks.DiscussionUnanswered, webhooks.CommentCreated}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	cat, err := e.q.CreateDiscussionCategory(e.ctx, store.CreateDiscussionCategoryParams{ProjectID: e.p.ID, Slug: "preguntas", Name: "Preguntas", Kind: "pregunta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateDiscussion(e.ctx, store.CreateDiscussionParams{ProjectID: e.p.ID, Number: 1, CategoryID: cat.ID, Title: "¿Cómo se instala?", AuthorName: "ana"}); err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	cs.Register(conv.Kind{Name: "discussion", Label: "discusión", Ref: func(k string) string { return "discusión #" + k }, Path: func(k string) string { return "/discusiones/" + k },
		Title: func(context.Context, store.Querier, uuid.UUID, string) string { return "¿Cómo se instala?" }})
	b := webhooks.Bridge{S: e.s, Conv: cs}
	happens := func(kind string, data map[string]any) {
		b.Hook(e.ctx, conv.Occurrence{Subject: conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: e.org.ID}, Kind: "discussion", Key: "1"},
			Actor: conv.Actor{Kind: "agent", Name: "bot"}, Kind: kind, Data: data})
	}
	happens(conv.OccurredDiscussionOpened, nil)
	happens("answer_marked", map[string]any{"comment_id": "abc"})
	if n := r.count(); n != 2 {
		t.Fatalf("entregas: %d, quiero 2", n)
	}
	var first, second webhooks.Envelope
	if err := json.Unmarshal(r.hits[0].body, &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(r.hits[1].body, &second); err != nil {
		t.Fatal(err)
	}
	if first.Type != webhooks.DiscussionCreated || first.Data["question"] != true || first.Data["category"] != "preguntas" {
		t.Fatalf("abierta: %+v", first)
	}
	if second.Type != webhooks.DiscussionAnswered || second.Data["comment_id"] != "abc" {
		t.Fatalf("respondida: %+v", second)
	}
	happens("answer_unmarked", nil)
	if n := r.count(); n != 3 {
		t.Fatalf("entregas: %d, quiero 3", n)
	}
	var third webhooks.Envelope
	if err := json.Unmarshal(r.hits[2].body, &third); err != nil {
		t.Fatal(err)
	}
	if third.Type != webhooks.DiscussionUnanswered || third.Data["title"] != "¿Cómo se instala?" {
		t.Fatalf("sin respuesta: %+v", third)
	}
	comment := func() {
		id := uuid.New()
		b.Hook(e.ctx, conv.Occurrence{Subject: conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: e.org.ID}, Kind: "discussion", Key: "1"},
			Actor: conv.Actor{Kind: "person", Name: "ana"}, Kind: "comment", CommentID: &id, Body: "vale"})
	}
	comment()
	if n := r.count(); n != 4 {
		t.Fatalf("un comentario en una discusión a la vista avisa: %d", n)
	}
	if err := e.q.HideDiscussion(e.ctx, store.HideDiscussionParams{ProjectID: e.p.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	happens("answer_marked", nil)
	happens("answer_unmarked", nil)
	comment()
	if n := r.count(); n != 4 {
		t.Fatalf("de una oculta no sale nada: %d", n)
	}
	// Lo ya anotado de ella tampoco se recoge después.
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 50})
	if err != nil || len(rows) != 0 {
		t.Fatalf("la actividad enseña una discusión oculta: %d filas (%v)", len(rows), err)
	}
}
