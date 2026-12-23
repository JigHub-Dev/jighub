package webhooks_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Editar o borrar un comentario avisa sin el texto; el borrado se recoge aunque el comentario ya no se enseñe.
func TestEventosDeComentarioEditadoYBorrado(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	types := []string{webhooks.CommentEdited, webhooks.CommentDeleted}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "c", URL: r.srv.URL, Events: types}); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.q.InsertComment(e.ctx, store.InsertCommentParams{ProjectID: e.p.ID, SubjectKind: "land", SubjectKey: "3", Role: "comment", AuthorKind: "user", AuthorID: &ana.ID, AuthorName: "ana", Body: "zzantes"})
	if err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	b := webhooks.Bridge{S: e.s, Conv: cs}
	cs.SetHook(b.Hook)
	actor := conv.User(ana.ID, ana.Handle)
	if _, err := cs.EditComment(e.ctx, c.ID, actor, "zzdespues"); err != nil {
		t.Fatal(err)
	}
	if err := cs.DeleteComment(e.ctx, c.ID, actor); err != nil {
		t.Fatal(err)
	}
	if r.count() != 2 {
		t.Fatalf("entregas: %d, quiero 2", r.count())
	}
	for i, typ := range types {
		var env webhooks.Envelope
		if err := json.Unmarshal(r.hits[i].body, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != typ || env.Data["comment_id"] != c.ID.String() || strings.Contains(string(r.hits[i].body), "zz") {
			t.Fatalf("entrega %d: %s", i, r.hits[i].body)
		}
	}
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 1 || rows[0].Kind != webhooks.CommentDeleted || strings.Contains(string(rows[0].Data), "actor_id") {
		t.Fatalf("en la actividad: %d filas (%v)", len(rows), err)
	}
}

// Cancelar «unir cuando pase» avisa; al recoger eventos van sin el motivo ni quién.
func TestEventoDeUnionAutomaticaCancelada(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "u", URL: r.srv.URL, Events: []string{webhooks.ProposalAutoMergeCanceled}}); err != nil {
		t.Fatal(err)
	}
	cs := conv.New(e.pool, e.q)
	cs.Register(conv.Kind{Name: "proposal", Label: "propuesta", Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/propuestas/" + k }})
	b := webhooks.Bridge{S: e.s, Conv: cs}
	cs.SetHook(b.Hook)
	sub := conv.Subject{Project: conv.Project{ID: e.p.ID, OrgID: e.org.ID}, Kind: "proposal", Key: "2"}
	cs.Tell(e.ctx, sub, conv.Agent("bot"), "proposal_automerge_off", map[string]any{"reason": "MOTIVO-DE-LA-CANCELACION"})
	if r.count() != 1 || !strings.Contains(string(r.hits[0].body), "MOTIVO-DE") {
		t.Fatalf("entregas: %d", r.count())
	}
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 1 || strings.Contains(string(rows[0].Data), "MOTIVO") {
		t.Fatalf("en la actividad: %d filas (%v)", len(rows), err)
	}
}

// Editar una versión publicada dice qué cambió, sin las notas; al recoger eventos tampoco va el título.
func TestEventoDeVersionEditada(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "v", URL: r.srv.URL, Events: []string{webhooks.ReleaseEdited}}); err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	b.ReleaseEdited(e.ctx, e.p, releases.Release{Tag: "v1", Title: "TITULO-DE-LA-VERSION", NotesMD: "NOTAS-DE-LA-VERSION", Tx: 3}, "nadie", []string{"notes"})
	if r.count() != 1 || strings.Contains(string(r.hits[0].body), "NOTAS-DE") {
		t.Fatalf("entregas: %d", r.count())
	}
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 1 || strings.Contains(string(rows[0].Data), "TITULO") || !strings.Contains(string(rows[0].Data), "notes") {
		t.Fatalf("en la actividad: %d filas (%v)", len(rows), err)
	}
}

// Las notas de un incidente avisan sin el texto y solo las recogen los miembros.
func TestEventosDeNotasDeIncidente(t *testing.T) {
	e := setup(t)
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	hechos.NotaDeIncidente(e.ctx, e.q, e.p, hechos.IncidentNoteAdded, authz.ActorOf(ana), 7, 5)
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(false), MaxRows: 10})
	if err != nil || len(rows) != 0 {
		t.Fatalf("quien no es miembro: %d filas (%v)", len(rows), err)
	}
	rows, err = e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(true), MaxRows: 10})
	if err != nil || len(rows) != 1 || rows[0].Kind != webhooks.IncidentNoteAdded || !strings.Contains(string(rows[0].Data), "/incidentes/7") {
		t.Fatalf("un miembro: %d filas (%v)", len(rows), err)
	}
	// La de un tronco de versión lleva el tronco y apunta a él, no al incidente de principal con el mismo número.
	hechos.NotaDeIncidenteDeTronco(e.ctx, e.q, e.p, hechos.IncidentNoteAdded, authz.ActorOf(ana), "v1", 7, 6)
	rows, err = e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(true), MaxRows: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("con la del tronco: %d filas (%v)", len(rows), err)
	}
	n := 0
	for _, row := range rows {
		if strings.Contains(string(row.Data), "/troncos?tronco=v1#incidente-7") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("la nota del tronco no apunta al tronco: %s / %s", rows[0].Data, rows[1].Data)
	}
}

// Con la wiki apagada lo anotado de ella deja de recogerse, también por los miembros, y vuelve al encenderla.
func TestConLaWikiApagadaSusEventosNoSeRecogen(t *testing.T) {
	e := setup(t)
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	hechos.Apuntar(e.ctx, e.q, e.p, hechos.WikiDeleted, authz.ActorOf(ana), nil)
	params := store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(true), MaxRows: 10}
	for _, c := range []struct {
		off  bool
		want int
	}{{true, 0}, {false, 1}} {
		if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET wiki_off = $1`, c.off); err != nil {
			t.Fatal(err)
		}
		if rows, err := e.q.ListFeedEvents(e.ctx, params); err != nil || len(rows) != c.want {
			t.Fatalf("wiki apagada=%v: %d filas (%v)", c.off, len(rows), err)
		}
	}
}
