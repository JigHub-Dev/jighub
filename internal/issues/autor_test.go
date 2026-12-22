package issues_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// D36: qué puede hacer con un issue quien lo abrió, con y sin triaje.
func TestAuthorRights(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	caro := conv.User(e.newUser(t, "caro").ID, "caro")
	i, err := e.svc.Create(ctx, e.cp, caro, issues.CreateInput{Title: "Uno"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(label string, actor conv.Actor, triage bool, rewrite, reopen error) {
		t.Helper()
		got, err := e.svc.Get(ctx, e.cp, i.Number)
		if err != nil {
			t.Fatal(err)
		}
		r, err := e.svc.RightsOf(ctx, e.cp, got, actor, triage)
		if err != nil {
			t.Fatal(err)
		}
		if !errors.Is(r.Rewrite, rewrite) || !errors.Is(r.Reopen, reopen) {
			t.Fatalf("%s: reescribir = %v, reabrir = %v", label, r.Rewrite, r.Reopen)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	check("abierto", caro, false, nil, issues.ErrState)
	check("ajeno", ana, false, issues.ErrNotAuthor, issues.ErrState)

	must(e.svc.Close(ctx, e.cp, i.Number, caro, issues.Resolved, 0))
	check("lo cerró quien lo abrió", caro, false, nil, nil)
	// Un land firmado por un agente que se llama igual no es un cierre suyo.
	_, err = e.pool.Exec(ctx, "UPDATE issues SET closed_by_tx = 5 WHERE id = $1", i.ID)
	must(err)
	needs := func(want bool) {
		t.Helper()
		got, err := e.svc.Get(ctx, e.cp, i.Number)
		must(err)
		r, err := e.svc.RightsOf(ctx, e.cp, got, caro, false)
		must(err)
		if r.NeedsReason != want {
			t.Fatalf("NeedsReason = %v", r.NeedsReason)
		}
	}
	check("lo cerró un land", caro, false, nil, nil)
	needs(true)
	_, err = e.pool.Exec(ctx, "UPDATE issues SET closed_by_tx = NULL, closed_by = NULL WHERE id = $1", i.ID)
	must(err)
	check("no se sabe quién lo cerró", caro, false, issues.ErrAuthorClosed, issues.ErrAuthorClosed)

	must(e.svc.Reopen(ctx, e.cp, i.Number, ana))
	must(e.svc.Close(ctx, e.cp, i.Number, ana, issues.NotPlanned, 0))
	check("lo cerró otra persona", caro, false, issues.ErrAuthorClosed, issues.ErrAuthorClosed)
	needs(false)
	check("triaje", ana, true, nil, nil)

	must(e.svc.Lock(ctx, e.cp, i.Number, ana, "ruido"))
	edits := func(actor conv.Actor, triage bool, want error) {
		t.Helper()
		got, err := e.svc.Get(ctx, e.cp, i.Number)
		must(err)
		r, err := e.svc.RightsOf(ctx, e.cp, got, actor, triage)
		must(err)
		if !errors.Is(r.EditComments, want) {
			t.Fatalf("editar comentarios = %v, quería %v", r.EditComments, want)
		}
	}
	edits(caro, false, issues.ErrAuthorEdit)
	edits(caro, true, nil)
	edits(ana, false, issues.ErrAuthorEdit) // tampoco quien no lo abrió: es de todos los que no tienen triaje
	check("issue bloqueado", caro, false, issues.ErrAuthorLocked, issues.ErrAuthorLocked)
	check("bloqueado, con triaje", caro, true, nil, nil)
	_, err = e.pool.Exec(ctx, "UPDATE issues SET closed_by_tx = 5 WHERE id = $1", i.ID)
	must(err)
	check("bloqueado y cerrado por un land", caro, false, issues.ErrAuthorLocked, issues.ErrAuthorLocked)
	must(e.svc.Unlock(ctx, e.cp, i.Number, ana))
	must(e.conv.LockSubject(ctx, issues.Subject(e.cp, i.Number), ana, ""))
	check("conversación bloqueada", caro, false, issues.ErrAuthorLocked, issues.ErrAuthorLocked)
	_, err = e.conv.UnlockSubject(ctx, issues.Subject(e.cp, i.Number), ana)
	must(err)

	// Transferido: el original se queda en manos del triaje, aunque lo hubiera cerrado quien lo abrió.
	must(e.svc.Reopen(ctx, e.cp, i.Number, ana))
	must(e.svc.Close(ctx, e.cp, i.Number, caro, issues.Resolved, 0))
	otro, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	must(err)
	_, err = e.svc.Transfer(ctx, e.cp, i.Number, conv.Project{ID: otro.ID}, ana)
	must(err)
	check("transferido", caro, false, issues.ErrAuthorMoved, issues.ErrAuthorMoved)
}

// Lo que cerró un cambio y reabrió quien abrió el issue no lo toca la reversión posterior de ese cambio. Y «Cerrar sin esperar
// las pruebas» es un cierre a mano de quien lo pulsa: el de otra persona no lo reabre quien abrió el issue.
func TestAuthorReopenAndFixes(t *testing.T) {
	e, sync := fixesEnv(t) // el issue #1 lo abrió ana
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	rights := func() issues.Rights {
		t.Helper()
		i, err := e.svc.Get(ctx, e.cp, 1)
		if err != nil {
			t.Fatal(err)
		}
		r, err := e.svc.RightsOf(ctx, e.cp, i, ana, false)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	e.land(t, 1, "land", "fixes #1", "", nil)
	if i := sync(jigd.PruebasAMano, 0, 1); i.Open() {
		t.Fatal("en modo manual cierra al entrar")
	}
	if r := rights(); r.Reopen != nil || !r.NeedsReason {
		t.Fatalf("cerrado al entrar: %+v", r)
	}
	if err := e.svc.Reopen(ctx, e.cp, 1, ana); err != nil {
		t.Fatal(err)
	}
	of := int64(1)
	e.land(t, 2, "revert", "revierte @1", "", &of)
	if i := sync(jigd.PruebasAMano, 0, 2); !i.Open() {
		t.Fatal("la reversión cerró lo reabierto")
	}
	var reopened int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM conv_events WHERE subject_kind = 'issue' AND subject_key = '1' AND kind = 'reopened'").Scan(&reopened); err != nil || reopened != 1 {
		t.Fatalf("la reversión no vuelve a reabrirlo: %d %v", reopened, err)
	}

	e.land(t, 3, "land", "fixes #1", "", nil)
	sync(jigd.PruebasSolas, 0, 3)
	otra := conv.User(e.newUser(t, "beto").ID, "beto")
	if err := e.svc.CloseWithoutTests(ctx, e.cp, 1, otra); err != nil {
		t.Fatal(err)
	}
	if r := rights(); r.Reopen != issues.ErrAuthorClosed {
		t.Fatalf("lo cerró otra persona sin esperar las pruebas: %+v", r)
	}
	if err := e.svc.Reopen(ctx, e.cp, 1, otra); err != nil {
		t.Fatal(err)
	}
	e.land(t, 4, "land", "fixes #1", "", nil)
	sync(jigd.PruebasSolas, 0, 4)
	if err := e.svc.CloseWithoutTests(ctx, e.cp, 1, ana); err != nil {
		t.Fatal(err)
	}
	if r := rights(); r.Reopen != nil || r.NeedsReason {
		t.Fatalf("lo pulsó ella: es un cierre suyo: %+v", r)
	}
}
