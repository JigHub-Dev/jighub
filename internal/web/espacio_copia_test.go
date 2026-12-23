package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Ajustes → Espacio deja borrar la copia de lo que entró; la propuesta lo dice, enlaza el cambio y sigue enseñando el diff.
func TestEspacioBorrarLaCopiaDeLoUnido(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB, c.MergedFreeMB = 10, 100 })
	e.login(t)
	if _, err := e.pl.Exec(t.Context(), `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	lastJigd.bytes["jig"] = 1 << 20
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Guía"}, "modo": {"archivo"}, "ruta": {"docs/uno.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	if w := e.postSeen(t, "/equipo/jig/propuestas/1/unir", url.Values{"version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("unir: %d %s", w.Code, w.Body.String())
	}
	// diff.json de un solo archivo guardado también aparta memoria antes de leerlo: sin sitio, 503 para una visita anónima.
	crowded := func(path string) {
		t.Helper()
		who := uuid.New()
		held := authz.WithActor(t.Context(), func() authz.Actor { return authz.Actor{ID: who} })
		_, release, err := tope.Heavy.Reserve(held, tope.Heavy.Max())
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		cookie := e.cookie
		e.cookie = nil
		defer func() { e.cookie = cookie }()
		if w := e.get(t, path); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("sin memoria: %d %s", w.Code, w.Body.String())
		}
	}
	t.Cleanup(tope.Heavy.SetWaitForTest(20 * time.Millisecond))
	crowded("/equipo/jig/propuestas/1/diff.json?archivo=docs/uno.md")
	page := e.get(t, "/ajustes/espacio")
	expect(t, page, 200, "Borrar la copia de lo que entró")
	_, rest, ok := strings.Cut(page.Body.String(), `action="/ajustes/espacio/propuestas/`)
	id, tail, _ := strings.Cut(rest, "/")
	if !ok || !strings.HasPrefix(tail, "borrar-copia") {
		t.Fatalf("formulario: %q %q", id, tail[:20])
	}
	if w := e.postForm(t, "/ajustes/espacio/propuestas/"+id+"/borrar-copia", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d %s", w.Code, w.Body.String())
	}
	expect(t, e.get(t, "/ajustes/espacio"), 200, "la copia de lo que entró ya se borró")
	expect(t, e.get(t, "/equipo/jig/propuestas/1"), 200, "la borró para liberar espacio", "docs/uno.md", "borró la copia de los archivos de la propuesta")
	cats := func() int {
		lastJigd.mu.Lock()
		defer lastJigd.mu.Unlock()
		return lastJigd.cats
	}
	// Con sesión la lista no lee nada: cada archivo se pide al elegirlo. El tronco de la prueba no lo tiene y se dice, sin diff
	// vacío que parezca «sin cambios».
	n := cats()
	expect(t, e.get(t, "/equipo/jig/propuestas/1/diff.json"), 200, `"pending":true`)
	if got := cats(); got != n {
		t.Fatalf("la lista leyó %d archivos", got-n)
	}
	expect(t, e.get(t, "/equipo/jig/propuestas/1/diff.json?archivo=docs/uno.md"), 200, `"gone":true`, "La copia se borró")
	if got := cats() - n; got < 1 || got > 4 {
		t.Fatalf("un archivo: %d lecturas", got)
	}
	// La API, igual: sin ?diff no lee y con él, un archivo.
	tokenOwner := mustUser(t, e, "ana")
	raw, _, err := tokens.New(e.pl, authz.New(e.q)).Create(t.Context(), accounts.Caller{Actor: authz.ActorOf(tokenOwner), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: tokenOwner, Name: "copia", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	api := func(query, token string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/projects/equipo/jig/proposals/1"+query, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("api %s: %d %s", query, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	n = cats()
	api("", raw)
	api("", "")
	if body := api("?diff=docs/uno.md", ""); !strings.Contains(body, "La copia se liberó") || cats() != n {
		t.Fatalf("sin token no se lee de jig: %d %s", cats()-n, body)
	}
	if body := api("?diff=docs/uno.md", raw); !strings.Contains(body, "La copia se borró") || cats()-n < 1 || cats()-n > 4 {
		t.Fatalf("con token: %d %s", cats()-n, body)
	}
	// Sin sesión, ni la página ni el diff (entero o por archivo) leen nada de jig.
	e.cookie = nil
	n = cats()
	expect(t, e.get(t, "/equipo/jig/propuestas/1/archivos"), 200, "la borró para liberar espacio", "/equipo/jig/cambio/")
	expect(t, e.get(t, "/equipo/jig/propuestas/1/diff.json"), 200, `"gone":true`, "La copia se liberó")
	expect(t, e.get(t, "/equipo/jig/propuestas/1/diff.json?archivo=docs/uno.md"), 200, `"gone":true`, "La copia se liberó")
	if got := cats(); got != n {
		t.Fatalf("una visita anónima leyó %d archivos", got-n)
	}
}
