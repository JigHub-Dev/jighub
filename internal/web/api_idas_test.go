package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/web"
)

// Leer por la API un proyecto y sus issues va a la base pocas veces: la ficha, el proyecto y los permisos se leen juntos, y los
// datos de la lista también. El tope cuenta idas, no consultas.
func TestLaAPILeeJunto(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.login(t)
	if w := e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Una"}, "texto": {"cuerpo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	token := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	pool, seen := dbtest.Contado(t, e.pool(t))
	srv, err := web.New(ctx, config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo",
		OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	h := srv.Handler()
	for path, most := range map[string]int{"/api/v1/projects/equipo/jig": 4, "/api/v1/projects/equipo/jig/issues": 6} {
		var trips int
		for range 3 { // las primeras escriben lo que solo pasa una vez (último uso de la ficha)
			seen.Tomar("")
			r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
			}
			trips = seen.Idas()
		}
		t.Logf("%s: %d idas", path, trips)
		if trips > most {
			t.Errorf("%s: %d idas a la base, y su tope es %d: %q", path, trips, most, seen.Tomar(""))
		}
	}
}
