package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/web"
)

// Quien abre un proyecto espera cada ida a la base en fila: la portada, con sesión y en la segunda visita, no pasa de 10, con
// solo el README, con la fila de documentos, con versión y despliegues, y siendo público.
func TestPortadaEnPocasIdas(t *testing.T) {
	const jig = `(SELECT id FROM projects WHERE slug = 'jig')`
	full := []string{
		`INSERT INTO environments (project_id, name, position) VALUES (` + jig + `, 'pruebas', 0), (` + jig + `, 'produccion', 1)`,
		`INSERT INTO deployments (project_id, environment_id, tx, state, finished_at) SELECT project_id, id, 2, 'correcto', now() FROM environments`,
		`INSERT INTO releases (project_id, tag, tx, title, state, created_by, published_at) VALUES (` + jig + `, 'v1.0.0', 2, 'Primera', 'published', 'ana', now())`,
		`INSERT INTO release_assets (release_id, format, name, state, size) SELECT id, 'zip', 'jig-v1.0.0.zip', 'ready', 1234 FROM releases`,
		`INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason) VALUES (` + jig + `, now() - interval '1 day', now() + interval '3 days', 'Cierre de año')`,
		`UPDATE projects SET topics = '{go}' WHERE slug = 'jig'`,
	}
	for _, c := range []struct {
		name string
		docs bool
		sql  []string
		sees string
	}{
		{name: "solo README"},
		{name: "con documentos", docs: true, sees: "docs-fila"},
		{name: "con versión y despliegues", docs: true, sql: full, sees: "v1.0.0"},
		{name: "público con versión y despliegues", sql: append([]string{`UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`}, full...), sees: "v1.0.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t)
			e.login(t)
			pool, count := dbtest.Contado(t, e.pool(t))
			cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
			srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
			if err != nil {
				t.Fatal(err)
			}
			srv.Bootstrap(ctx)
			e.h = srv.Handler()
			if c.docs {
				conDocs("")
			}
			for _, q := range c.sql {
				e.sql(t, q)
			}
			e.sql(t, `UPDATE users SET created_at = '2026-01-01'`) // así le faltan las novedades y se pregunta si las leyó
			// open pide la portada como el navegador, que es como la cabecera viaja con la entrada al proyecto.
			open := func() *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/", nil)
				r.AddCookie(e.cookie)
				r.Header.Set("Accept", "text/html")
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				return w
			}
			expect(t, open(), http.StatusOK)
			count.Tomar("")
			expect(t, open(), http.StatusOK, c.sees)
			idas := count.Idas()
			var names []string
			for _, q := range count.Tomar("") {
				first, _, _ := strings.Cut(q, "\n")
				names = append(names, first)
			}
			t.Logf("%d consultas, %d idas\n%s", len(names), idas, strings.Join(names, "\n"))
			if idas > 10 {
				t.Errorf("la portada va %d veces a la base y el tope son 10", idas)
			}
		})
	}
}
