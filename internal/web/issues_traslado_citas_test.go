package web_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Un issue que pasa de un proyecto privado a uno público no nombra el de origen en sus textos: ni en los `#n`, ni en el enlace
// de la cita de un comentario, ni en los demás enlaces a sus páginas.
func TestIssueTrasladadoDeUnPrivadoNoLoNombra(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "bodega", Name: "Bodega", JigdProject: "bodega", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, "UPDATE projects SET visibility = 'public' WHERE slug = 'jig'")
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.post(t, path, form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("POST %s: %d", path, w.Code)
		}
	}
	const src = "/equipo/bodega/issues"
	post(src, url.Values{"titulo": {"Uno"}, "body": {"texto"}})
	post(src+"/1/comentarios", url.Values{"body": {"falla como en #1"}})
	var comment string
	if err := e.pool(t).QueryRow(ctx, "SELECT id::text FROM conv_comments WHERE body = 'falla como en #1'").Scan(&comment); err != nil {
		t.Fatal(err)
	}
	form := expect(t, e.get(t, src+"/nuevo?desde="+comment), http.StatusOK)
	quote := regexp.MustCompile(`(?s)<textarea[^>]*name="body"[^>]*>(.*?)</textarea>`).FindStringSubmatch(form)
	if quote == nil || !strings.Contains(quote[1], "/equipo/bodega/issues/1#c-") {
		t.Fatal("el formulario no trae la cita con su enlace")
	}
	post(src, url.Values{"titulo": {"Cita"}, "body": {html.UnescapeString(quote[1]) + "\n[a.go, línea 4 en @3](/equipo/bodega/archivo/@3/a.go#L4)\n"}})
	post(src+"/2/transferir", url.Values{"proyecto": {"jig"}})

	e.cookie = nil // alguien sin cuenta
	for _, path := range []string{"/equipo/jig/issues/1", "/api/v1/projects/equipo/jig/issues/1"} {
		b := expect(t, e.get(t, path), http.StatusOK, "falla como en", "a.go, línea 4")
		unseen(t, b, "bodega")
	}
	var named int
	if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM conv_comments c JOIN projects p ON p.id = c.project_id WHERE p.slug = 'jig' AND c.body LIKE '%bodega%'").Scan(&named); err != nil || named != 0 {
		t.Fatalf("textos guardados que nombran el origen: %d (%v)", named, err)
	}
}
