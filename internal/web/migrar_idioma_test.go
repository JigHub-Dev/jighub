package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/migrate"
)

// Lo que la migración deja escrito (en español) se pinta en el idioma de quien la mira.
func TestLaPaginaDeLaMigracionSaleEnElIdiomaDeQuienMira(t *testing.T) {
	o := newEnsOrigin(t, "github")
	r := newEnsRun(t, o)
	r.w.srv.SetMigrations(r.mig)
	id := r.start(t)
	if state := r.drive(t, context.Background(), id); state != migrate.StDone {
		t.Fatalf("estado %s\n%s", state, r.notes(t, id))
	}
	page := func(lang string) string {
		req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/migraciones/"+id.String(), nil)
		req.AddCookie(r.w.ana)
		req.AddCookie(&http.Cookie{Name: idioma.Cookie, Value: lang})
		w := httptest.NewRecorder()
		r.w.h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("%s: %d", lang, w.Code)
		}
		return w.Body.String()
	}
	if es := page("es"); !strings.Contains(es, "nuevo") {
		t.Fatalf("en español no dice cuántos son nuevos:\n%s", es)
	}
	if en := page("en"); strings.Contains(en, " nuevo") || !strings.Contains(en, " new") {
		t.Errorf("en inglés sigue en español:\n%s", en)
	}
}
