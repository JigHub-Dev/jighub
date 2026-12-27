package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/store"
)

// Quien llega sin cuenta desde un enlace que le pasaron, en inglés: ni muros sin explicar ni palabras en otro idioma.
func TestVisitaSinCuentaDesdeUnEnlace(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	jig := publicJig(t, e)
	open := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Accept-Language", "en")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}

	// La dirección que copia un miembro de su organización lleva a la página pública.
	for _, p := range []string{"/orgs/equipo", "/orgs/equipo/proyectos"} {
		if w := open(p); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo" {
			t.Errorf("%s: %d %q", p, w.Code, w.Header().Get("Location"))
		}
	}

	// Lo que de verdad pide cuenta manda a entrar y allí se dice por qué; quien va a entrar por su pie no lo ve.
	const why = "The page you opened needs an account"
	wall := open("/orgs/equipo/miembros")
	if wall.Code != http.StatusSeeOther || wall.Header().Get("Location") != "/entrar" {
		t.Fatalf("miembros sin cuenta: %d %q", wall.Code, wall.Header().Get("Location"))
	}
	var cookies []*http.Cookie
	for _, c := range wall.Result().Cookies() {
		if c.Name != auth.CookieName {
			cookies = append(cookies, c)
		}
	}
	expect(t, open("/entrar", cookies...), http.StatusOK, why, "Browse public projects")
	if b := body(open("/entrar")); strings.Contains(b, why) {
		t.Error("entrar por su pie no lleva el aviso de la página que pedía cuenta")
	}

	b := expect(t, open("/equipo/jig/"), http.StatusOK, `<span class="cod-vis">Public</span>`)
	if strings.Contains(b, ">Público<") {
		t.Error("la visibilidad sale en español")
	}
	expect(t, open("/reportar?direccion=%2Fequipo"), http.StatusOK, "Advertising, repeated or mass-generated content")
	expect(t, open("/equipo/jig/tronco"), http.StatusOK, "@1 to @3 of 3 changes")
	// La carpeta raíz de las estadísticas: la fila sale de un choque, que solo ven los miembros.
	if err := e.q.RecordLandClash(context.Background(), store.RecordLandClashParams{ProjectID: jig.ID, Seq: 1, AtMs: time.Now().UnixMilli(), Agent: "a", Paths: []string{"a.txt"}}); err != nil {
		t.Fatal(err)
	}
	expect(t, open("/equipo/jig/estadisticas", e.cookie), http.StatusOK, "(root)")
	// La ayuda está en inglés: ni el índice ni una página avisan de que solo hay español.
	for _, ruta := range []string{"/ayuda", "/ayuda/empezar"} {
		if b := body(open(ruta)); strings.Contains(b, "only available in Spanish") {
			t.Error("la ayuda en inglés dice que solo está en español: " + ruta)
		}
	}
	if b := body(open("/buscar?q=jig")); strings.Contains(b, `href="/buscar/codigo`) || strings.Contains(b, `href="/buscar/cambios`) {
		t.Error("sin cuenta se ofrecen búsquedas que mandan a entrar")
	}
}

// Ya con cuenta y sin ser del proyecto: se ve qué se puede hacer, sin botones que acaban en «no puedes» ni frases pegadas.
func TestVisitaQueQuiereContribuir(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	publicJig(t, e)
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "vera", DisplayName: "Vera"})
	if err != nil {
		t.Fatal(err)
	}
	outside := &env{srv: e.srv, h: e.h, q: e.q, service: e.service, pl: e.pl}
	outside.sessionFor(t, u.ID)
	get := func(path string) string {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("Accept-Language", "en")
		r.AddCookie(outside.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return expect(t, w, http.StatusOK)
	}
	home := get("/equipo/jig/")
	for _, want := range []string{`href="/equipo/jig/derivar"`, ">Watch<"} {
		if !strings.Contains(home, want) {
			t.Errorf("portada: falta %q", want)
		}
	}
	if strings.Contains(home, "/wiki/nueva") {
		t.Error("sin permiso de la wiki no se ofrece «New page»: responde «no puedes»")
	}
	how := get("/equipo/jig/contribuir")
	for _, glued := range []string{"</span>runs", "</a>there."} {
		if strings.Contains(how, glued) {
			t.Errorf("cómo contribuir: palabras pegadas en %q", glued)
		}
	}
	if !strings.Contains(how, `</span> runs`) {
		t.Error("cómo contribuir: falta el paso de jig")
	}
}
