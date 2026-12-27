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

// La página de una carpeta, en la segunda visita: con sesión va 4 veces a la base (entrada, proyecto con la cabecera, permisos
// y lo de la carpeta) y sin cuenta otras 4 (entrada, proyecto, cabecera y lo de la carpeta). Una congelación suma sus pases.
func TestCarpetaEnPocasIdas(t *testing.T) {
	const publico = `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`
	const congelado = `INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason)
		SELECT id, now() - interval '1 day', now() + interval '3 days', 'Cierre' FROM projects WHERE slug = 'jig'`
	for _, c := range []struct {
		name, path string
		visita     bool
		sql        []string
		tope       int
		ve         string
	}{
		{name: "raíz", path: "/equipo/jig/arbol/", tope: 4, ve: "README.md"},
		{name: "carpeta en un @N", path: "/equipo/jig/arbol/@2/src", tope: 4, ve: "a.go"},
		{name: "pública y congelada", path: "/equipo/jig/arbol/src", sql: []string{publico, congelado}, tope: 5, ve: "Cierre"},
		{name: "sin cuenta", path: "/equipo/jig/arbol/src", visita: true, sql: []string{publico}, tope: 4, ve: "a.go"},
		{name: "sin cuenta y congelada", path: "/equipo/jig/arbol/src", visita: true, sql: []string{publico, congelado}, tope: 5, ve: "Cierre"},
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
			for _, q := range c.sql {
				e.sql(t, q)
			}
			e.sql(t, `UPDATE users SET created_at = '2026-01-01'`) // así le faltan las novedades y se pregunta si las leyó
			open := func() *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+c.path, nil)
				if !c.visita {
					r.AddCookie(e.cookie)
				}
				r.Header.Set("Accept", "text/html")
				w := httptest.NewRecorder()
				e.h.ServeHTTP(w, r)
				return w
			}
			expect(t, open(), http.StatusOK)
			count.Tomar("")
			expect(t, open(), http.StatusOK, c.ve)
			idas := count.Idas()
			var names []string
			for _, q := range count.Tomar("") {
				first, _, _ := strings.Cut(q, "\n")
				names = append(names, first)
			}
			t.Logf("%d consultas, %d idas\n%s", len(names), idas, strings.Join(names, "\n"))
			if idas > c.tope {
				t.Errorf("la carpeta va %d veces a la base y el tope son %d", idas, c.tope)
			}
		})
	}
}
