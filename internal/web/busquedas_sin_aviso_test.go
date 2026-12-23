package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
)

// Un proyecto con demasiadas coincidencias no avisa: se dice al guardar y en la lista, solo a quien lo puede leer.
func TestBusquedaGuardadaQueNoCabe(t *testing.T) {
	repo := fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"muchas.txt": strings.Repeat("repetida\n", 1200)}},
	}}
	e := newBusqEnv(t, repo)
	ctx := context.Background()
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: equipo.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	fj := fakejigd.New(t, repo)
	snap, err := codesearch.Walk(ctx, fj.Client, jig.JigdProject, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&codesearch.Indexer{DB: e.pl, Jigd: fj.Client}).Ensure(ctx, jig.ID, jig.JigdProject, snap); err != nil {
		t.Fatal(err)
	}
	if err := codesearch.SetState(ctx, e.pl, jig.ID, codesearch.State{Tx: 1, Files: len(snap.Files)}); err != nil {
		t.Fatal(err)
	}
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	owner := e.cookie
	e.sessionFor(t, luis.ID)
	defer func() { e.cookie = owner }()

	if w := e.post(t, "/ajustes/busquedas", url.Values{"q": {"repetida"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d %s", w.Code, body(w))
	}
	expect(t, e.get(t, "/ajustes/busquedas"), 200, "No avisa de equipo/jig")

	// Deja de leerlo: ni se nombra.
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	if got := body(e.get(t, "/ajustes/busquedas")); strings.Contains(got, "equipo/jig") {
		t.Errorf("nombra un proyecto que no lee: %s", got)
	}
}
