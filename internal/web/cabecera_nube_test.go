package web_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// En la nube una ruta solo ve su organización, pero el contador de la cabecera es de la persona: tiene que decir lo mismo en
// las páginas de cualquiera de sus organizaciones que en la bandeja.
func TestContadorDeCabeceraCuentaTodasLasOrganizacionesPropias(t *testing.T) {
	e := newDeriveEnv(t) // bea es de «acme»; el proyecto «jig» es de «equipo»
	ctx := context.Background()
	propio, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "app", Name: "app", JigdProject: "acme.app", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	bea := mustUser(t, e.env, "bea")
	for _, p := range []store.Project{e.origin, propio} {
		if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &bea.ID, ProjectID: p.ID, Kind: "mention",
			SubjectKind: "issue", SubjectKey: "1", FromName: "ana", Excerpt: "@bea"}); err != nil {
			t.Fatal(err)
		}
	}
	cifra := regexp.MustCompile(`class="cifra[^"]*">\s*(\d+)`)
	for _, path := range []string{"/avisos", "/orgs/acme/miembros", "/acme/app/issues"} {
		w := e.get(t, path)
		expect(t, w, 200)
		m := cifra.FindStringSubmatch(w.Body.String())
		if m == nil || m[1] != "2" {
			t.Errorf("%s: la cabecera cuenta %v, quería 2", path, m)
		}
	}
}

// Con proyectos de varias organizaciones, la lista dice de cuál es cada uno; con una sola, no hace falta.
func TestListaDeProyectosDiceLaOrganizacionSiHayVarias(t *testing.T) {
	e := newDeriveEnv(t)
	if body := e.get(t, "/proyectos").Body.String(); strings.Contains(body, `>equipo/</span>`) {
		t.Fatalf("con una sola organización no hace falta nombrarla")
	}
	_, err := e.q.EnsureProject(context.Background(), store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "app", Name: "app", JigdProject: "acme.app", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	body := e.get(t, "/proyectos").Body.String()
	for _, want := range []string{`>equipo/</span>`, `>acme/</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %s en la lista de proyectos", want)
		}
	}
}
