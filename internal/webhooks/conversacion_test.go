package webhooks_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Cerrar, bloquear y limitar avisan sin texto de la conversación; de una discusión oculta no sale nada.
func TestEventosDeConversacionCerradaOLimitada(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	types := []string{webhooks.DiscussionClosed, webhooks.ConversationLocked, webhooks.ConversationUnlocked, webhooks.InteractionLimited, webhooks.InteractionLifted}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "c", URL: r.srv.URL, Events: types}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := e.q.CreateDiscussionCategory(e.ctx, store.CreateDiscussionCategoryParams{ProjectID: e.p.ID, Slug: "general", Name: "General", Kind: "general"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateDiscussion(e.ctx, store.CreateDiscussionParams{ProjectID: e.p.ID, Number: 1, CategoryID: cat.ID, Title: "TITULO-DE-LA-DISCUSION", AuthorName: "ana"}); err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	cs.Register(conv.Kind{Name: "discussion", Label: "discusión", Ref: func(k string) string { return "discusión #" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	b := webhooks.Bridge{S: e.s, Conv: cs}
	cs.SetHook(b.Hook)
	sub := conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: e.org.ID}, Kind: "discussion", Key: "1"}
	actor := conv.User(ana.ID, ana.Handle)

	if err := cs.LockSubject(e.ctx, sub, actor, "ruido"); err != nil {
		t.Fatal(err)
	}
	if was, err := cs.UnlockSubject(e.ctx, sub, actor); err != nil || !was {
		t.Fatalf("desbloquear: %v %v", was, err)
	}
	cs.Announce(e.ctx, sub, actor, conv.OccurredDiscussionClosed)
	com := community.New(e.pool, e.q)
	com.OnLimit = b.InteractionLimit
	if _, err := com.SetLimit(e.ctx, e.p, ana, community.LimitMembersOnly, "24h", 0, "MOTIVO-DEL-LIMITE"); err != nil {
		t.Fatal(err)
	}
	if had, err := com.LiftLimit(e.ctx, e.p, ana); err != nil || !had {
		t.Fatalf("quitar el límite: %v %v", had, err)
	}

	want := []string{webhooks.ConversationLocked, webhooks.ConversationUnlocked, webhooks.DiscussionClosed, webhooks.InteractionLimited, webhooks.InteractionLifted}
	if r.count() != len(want) {
		t.Fatalf("entregas: %d, quiero %d", r.count(), len(want))
	}
	for i, typ := range want {
		var env webhooks.Envelope
		if err := json.Unmarshal(r.hits[i].body, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != typ || strings.Contains(string(r.hits[i].body), "MOTIVO-DEL-LIMITE") {
			t.Fatalf("entrega %d: %s", i, r.hits[i].body)
		}
		if typ == webhooks.InteractionLimited && (env.Data["limit"] != community.LimitMembersOnly || env.Data["until"] == nil || env.Actor != "") {
			t.Fatalf("límite: %+v", env)
		}
	}

	// Lo que se recoge con GET …/events no lleva títulos ni quién moderó.
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(want) {
		t.Fatalf("en la actividad: %d, quiero %d", len(rows), len(want))
	}
	for _, row := range rows {
		data := string(row.Data)
		if strings.Contains(data, "TITULO") || strings.Contains(data, "actor_id") {
			t.Fatalf("%s: %s", row.Kind, data)
		}
	}

	if err := e.q.HideDiscussion(e.ctx, store.HideDiscussionParams{ProjectID: e.p.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	cs.Announce(e.ctx, sub, actor, conv.OccurredDiscussionClosed)
	cs.Announce(e.ctx, sub, actor, "locked")
	if r.count() != len(want) {
		t.Fatalf("de una oculta no sale nada: %d", r.count())
	}
}
