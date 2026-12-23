package webhooks_test

import (
	"encoding/json"
	"testing"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// «contributor.new» sale una vez, para quien no tiene rol; la dueña de la organización no es nueva.
func TestEventoDeContribuyenteNuevo(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "n", URL: r.srv.URL, Events: []string{webhooks.ContributorNew}}); err != nil {
		t.Fatal(err)
	}
	p, err := e.q.ProjectByID(e.ctx, e.p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	p.DiscussionsOn = true
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	bea, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := e.q.CreateDiscussionCategory(e.ctx, store.CreateDiscussionCategoryParams{ProjectID: p.ID, Slug: "general", Name: "General", Kind: "general"})
	if err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	cs.Register(conv.Kind{Name: "discussion", Label: "discusión", Ref: func(k string) string { return "discusión #" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	cs.SetHook(webhooks.Bridge{S: e.s, Conv: cs, Newcomers: community.New(e.pool, e.q)}.Hook)
	open := func(n int32, u store.User) {
		if _, err := e.q.CreateDiscussion(e.ctx, store.CreateDiscussionParams{ProjectID: p.ID, Number: n, CategoryID: cat.ID, Title: "TITULO", AuthorID: &u.ID, AuthorName: u.Handle}); err != nil {
			t.Fatal(err)
		}
		key := "1"
		if n > 1 {
			key = "2"
		}
		cs.Announce(e.ctx, conv.Subject{Project: conv.Project{ID: p.ID, OrgID: e.org.ID}, Kind: "discussion", Key: key}, conv.User(u.ID, u.Handle), conv.OccurredDiscussionOpened)
	}
	open(1, ana)
	if r.count() != 0 {
		t.Fatalf("la dueña no es nueva: %d", r.count())
	}
	open(2, bea)
	if r.count() != 1 {
		t.Fatalf("entregas: %d, quiero 1", r.count())
	}
	var env webhooks.Envelope
	if err := json.Unmarshal(r.hits[0].body, &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != webhooks.ContributorNew || env.Actor != "bea" || env.Data["title"] != nil {
		t.Fatalf("%+v", env)
	}
	// Volver a anunciar lo mismo no repite el aviso.
	cs.Announce(e.ctx, conv.Subject{Project: conv.Project{ID: p.ID, OrgID: e.org.ID}, Kind: "discussion", Key: "2"}, conv.User(bea.ID, bea.Handle), conv.OccurredDiscussionOpened)
	if r.count() != 1 {
		t.Fatalf("repetido: %d", r.count())
	}
}
