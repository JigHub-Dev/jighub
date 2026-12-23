package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Las pantallas y los JSON de Código, en tabla: con un proyecto que no se puede leer responden como con uno que no existe, y
// nada de lo suyo sale. La web no atiende tokens: quien «no llega» es sin sesión, otra organización o una cuenta con acceso
// solo a otro proyecto.
func TestPermisosDeCodigoWebEnTabla(t *testing.T) {
	e := newCodeEnv(t) // e es Ana, dueña de «equipo»
	privadoConOtro(t, e)
	if _, err := e.q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "ajena", Name: "Ajena"}); err != nil {
		t.Fatal(err)
	}
	stranger, _ := e.account(t, "fuera", "ajena", "owner")
	bea, _ := e.conRol(t, "bea", "otro", "maintainer")
	reader, _ := e.conRol(t, "lectora", "jig", "reader")
	anon := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	blind := []struct {
		who string
		env *env
	}{{"sin sesión", anon}, {"de otra organización", stranger}, {"con acceso a otro proyecto", bea}}

	// Contenido, motivo y agente de «jig» (codeJigd).
	secrets := []string{"func A", "func B", "A llama a x", "luis"}
	noSecrets := func(who, path string, w *httptest.ResponseRecorder) {
		t.Helper()
		for _, s := range secrets {
			if strings.Contains(w.Body.String(), s) {
				t.Errorf("%s: %s enseña %q", who, path, s)
			}
		}
	}
	ghost := strings.NewReplacer("equipo/jig", "equipo/noexiste", "equipo%2Fjig", "equipo%2Fnoexiste")
	same := func(who, path string, w, g *httptest.ResponseRecorder) {
		t.Helper()
		loc := strings.ReplaceAll(g.Header().Get("Location"), "noexiste", "jig")
		if w.Code != g.Code || w.Header().Get("Location") != loc {
			t.Errorf("%s: %s se distingue de lo que no existe: %d %q / %d %q", who, path, w.Code, w.Header().Get("Location"), g.Code, loc)
		}
		if w.Code != http.StatusNotFound && w.Code != http.StatusFound && w.Code != http.StatusSeeOther {
			t.Errorf("%s: %s: %d", who, path, w.Code)
		}
		noSecrets(who, path, w)
	}

	pages := []string{
		"/comparar-con?con=equipo/otro",
		"/comparar-con/diff.json?con=equipo/otro&archivo=a.go",
		"/comparar-con/resumen.json?con=equipo/otro",
		"/borrados",
		"/borrados/a.go",
		"/debajo",
		"/debajo?desde=1&ruta=a.go",
		"/hablan/a.go",
		"/mas-cambiados",
		"/peso",
		"/por-hacer",
		"/cambio/2/resumen.json",
		"/cambio/2/analisis.json",
		"/diff-rango/1..3/resumen.json",
		"/diff-rango/1..3/analisis.json",
		"/propuestas/1/analisis/1",
		"/dependencias/revision?cambio=2",
		"/dependencias/dependientes",
	}
	forms := []string{"/analisis/avisos", "/analisis/descartar", "/color-archivo", "/ajustes/insignias", "/ajustes/insignias/clave", "/ajustes/insignias/clave/quitar"}
	badges := []string{"/insignia/cobertura.svg", "/insignia/propuestas.svg", "/insignia/verde.svg", "/insignia/cobertura.svg?clave=x"}
	for _, who := range blind {
		for _, p := range pages {
			path := "/equipo/jig" + p
			same(who.who, path, who.env.get(t, path), who.env.get(t, "/equipo/noexiste"+p))
		}
		for _, p := range forms {
			path := "/equipo/jig" + p
			form := url.Values{"ruta": {"a.go"}, "texto": {"x"}}
			same(who.who, path, who.env.postForm(t, path, form), who.env.postForm(t, "/equipo/noexiste"+p, form))
		}
		// Las insignias sin publicar: el mismo dibujo que las de un proyecto que no existe.
		for _, p := range badges {
			path := "/equipo/jig" + p
			w, g := who.env.get(t, path), who.env.get(t, "/equipo/noexiste"+p)
			if w.Code != http.StatusNotFound || g.Code != http.StatusNotFound || w.Body.String() != g.Body.String() {
				t.Errorf("%s: %s: %d / %d", who.who, path, w.Code, g.Code)
			}
		}
		// Las búsquedas entre proyectos que parten de él.
		for _, path := range []string{
			"/buscar/usos?nombre=A&proyecto=equipo/jig&ruta=a.go",
			"/buscar/definicion?nombre=A&proyecto=equipo/jig&ruta=a.go",
			"/buscar/afectados?proyecto=equipo/jig&cambio=2",
		} {
			same(who.who, path, who.env.get(t, path), who.env.get(t, ghost.Replace(path)))
		}
		w := who.env.get(t, "/orgs/equipo/dependencias")
		if strings.Contains(w.Body.String(), "/equipo/jig") {
			t.Errorf("%s: la página de dependencias de la organización nombra el cerrado", who.who)
		}
	}
	// El control: quien sí llega no recibe «no existe».
	for _, p := range []string{"/borrados", "/mas-cambiados", "/peso"} {
		if w := e.get(t, "/equipo/jig"+p); w.Code == http.StatusNotFound {
			t.Errorf("control: %s: %d", p, w.Code)
		}
	}

	// Comparación con un lado ilegible: Bea llega a «otro», no a «jig».
	for _, p := range []string{"/comparar-con?con=equipo/jig", "/comparar-con/diff.json?con=equipo/jig&archivo=a.go", "/comparar-con/resumen.json?con=equipo/jig"} {
		path := "/equipo/otro" + p
		w, g := bea.get(t, path), bea.get(t, "/equipo/otro"+ghost.Replace(p))
		if w.Code != http.StatusNotFound || g.Code != w.Code {
			t.Errorf("un lado ilegible: %s: %d / %d", path, w.Code, g.Code)
		}
		noSecrets("un lado ilegible", path, w)
	}

	// Solo leer no basta donde se escribe.
	for _, p := range []string{"/analisis/avisos", "/analisis/descartar", "/ajustes/insignias", "/ajustes/insignias/clave", "/ajustes/insignias/clave/quitar"} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig"+p, strings.NewReader("badge=coverage"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:8080")
		r.Header.Set("Accept", "application/json")
		r.AddCookie(reader.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
			t.Errorf("solo lectura: POST %s: %d %.200s", p, w.Code, w.Body.String())
		}
	}
}
