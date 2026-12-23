package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// El feed de la wiki es del proyecto público: en uno reservado no existe.
func TestFeedDeLaWiki(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	expect(t, e.cpost(t, "/equipo/jig/wiki", url.Values{"titulo": {"Operación"}, "texto": {"Cómo se opera."}, "motivo": {"Primera guía"}}), http.StatusSeeOther)
	setVisibility := func(v string) {
		org, err := e.q.GetOrgBySlug(context.Background(), "equipo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility = $1 WHERE org_id = $2 AND slug = 'jig'`, v, org.ID); err != nil {
			t.Fatal(err)
		}
	}
	setVisibility("private")
	expect(t, anon.get(t, "/equipo/jig/wiki.atom"), http.StatusNotFound)
	setVisibility("public")
	expect(t, anon.get(t, "/equipo/jig/wiki.atom"), http.StatusOK, "Operación", "Primera guía", "/equipo/jig/wiki/operacion/version/2")
}
