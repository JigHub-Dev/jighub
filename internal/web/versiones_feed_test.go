package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// bearerGet pide una dirección con un token y sin cookie (como un programa).
func (e *env) bearerGet(t *testing.T, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) newToken(t *testing.T, name string, perms ...string) string {
	t.Helper()
	w := e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {name}, "dias": {"30"}, "permiso": perms, "alcance": {"todos"}})
	tok := tokenRe.FindString(body(w))
	if tok == "" {
		t.Fatalf("no apareció el token %q", name)
	}
	return tok
}

func TestReleaseFeedLatestAndTokenDownload(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/versiones"
	read := e.newToken(t, "lectura", "project.read")

	// Sin versiones: la última no existe y el feed va vacío.
	expect(t, e.get(t, base+"/ultima"), http.StatusNotFound)
	b := expect(t, e.get(t, base+".atom"), 200, "<feed", "Versiones de equipo/jig")
	if strings.Contains(b, "<entry>") {
		t.Fatalf("feed vacío con entradas: %s", b)
	}
	// Un borrador no sale en el feed; una versión publicada sí.
	expect(t, e.postForm(t, base, url.Values{"etiqueta": {"v0.1"}, "titulo": {"Primera"}, "notas": {"Notas **a mano**."}, "cambio": {"2"}, "accion": {"borrador"}}), http.StatusSeeOther)
	if b := body(e.get(t, base+".atom")); strings.Contains(b, "<entry>") {
		t.Fatalf("un borrador no va en el feed: %s", b)
	}
	expect(t, e.postForm(t, base+"/v0.1/publicar", url.Values{}), http.StatusSeeOther)
	expect(t, e.postForm(t, base, url.Values{"etiqueta": {"v0.2-rc1"}, "titulo": {"Candidata"}, "cambio": {"2"}, "preliminar": {"1"}, "accion": {"publicar"}}), http.StatusSeeOther)

	w := e.get(t, base+".atom")
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/atom+xml") {
		t.Fatalf("tipo del feed: %q", ct)
	}
	b = expect(t, w, 200, "<entry>", "http://localhost:8080/equipo/jig/versiones/v0.1", "<title>Primera</title>", "&lt;strong&gt;a mano&lt;/strong&gt;", `term="preliminar"`, `rel="self"`)
	if w.Header().Get("Last-Modified") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cabeceras del feed de un proyecto privado: %v", w.Header())
	}
	// «Última» salta a la última publicada que no es preliminar.
	w = e.get(t, base+"/ultima")
	if w.Code != http.StatusFound || w.Header().Get("Location") != base+"/v0.1" {
		t.Fatalf("ultima: %d %q", w.Code, w.Header().Get("Location"))
	}
	// La lista de versiones anuncia su feed.
	expect(t, e.get(t, base), 200, `rel="alternate" type="application/atom+xml" href="/equipo/jig/versiones.atom"`)

	// Un proyecto privado: sin sesión ni token no se lee (404, igual que un proyecto que no existe: antes mandaba a entrar y eso
	// delataba que existía); con token, sí; un token malo es 401.
	anon := &env{h: e.h}
	if w := anon.get(t, base+".atom"); w.Code != http.StatusNotFound {
		t.Fatalf("anónimo en el feed privado: %d", w.Code)
	}
	expect(t, e.bearerGet(t, base+".atom", read), 200, "<entry>")
	expect(t, e.bearerGet(t, base+"/ultima", read), http.StatusFound)
	if w := e.bearerGet(t, base+".atom", "jh_pat_"+strings.Repeat("x", 40)); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("token malo: %d", w.Code)
	}

	// Descarga: espera a que los archivos estén listos y bájalos con el token (sin cookie).
	var name string
	for i := 0; i < 100 && name == ""; i++ {
		_, o := e.api(t, "/api/v1/projects/equipo/jig/releases/v0.1", read)
		for _, a := range o["assets"].([]any) {
			am := a.(map[string]any)
			if am["state"] == "ready" && strings.HasSuffix(am["name"].(string), ".zip") {
				name = am["name"].(string)
			}
		}
		if name == "" {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if name == "" {
		_, o := e.api(t, "/api/v1/projects/equipo/jig/releases/v0.1", read)
		t.Fatalf("los archivos de la versión no quedaron listos: %v", o["assets"])
	}
	dl := base + "/v0.1/descargar/" + name
	if w := anon.get(t, dl); w.Code != http.StatusNotFound { // lo privado, como lo que no existe
		t.Fatalf("descarga privada sin cuenta: %d", w.Code)
	}
	w = e.bearerGet(t, dl, read)
	if w.Code != 200 || w.Header().Get("X-Checksum-SHA256") == "" || !strings.HasPrefix(w.Header().Get("Cache-Control"), "private") {
		t.Fatalf("descarga con token: %d %v", w.Code, w.Header())
	}
	if w := e.bearerGet(t, dl+".sha256", read); w.Code != 200 || !strings.Contains(body(w), name) {
		t.Fatalf("suma con token: %d", w.Code)
	}
	if w := e.bearerGet(t, dl, "jh_pat_"+strings.Repeat("y", 40)); w.Code != http.StatusUnauthorized {
		t.Fatalf("descarga con token malo: %d", w.Code)
	}
	// Un token que no ve el proyecto (alcance de otro proyecto) no descarga: 404.
	other := e.newToken(t, "otro", "org.read")
	if w := e.bearerGet(t, dl, other); w.Code != http.StatusNotFound {
		t.Fatalf("token sin project.read: %d", w.Code)
	}

	// En un proyecto público todo se lee y se baja sin cuenta, con caché pública.
	if _, err := e.pl.Exec(context.Background(), `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, base+".atom"), 200, "<entry>")
	expect(t, anon.get(t, base+"/ultima"), http.StatusFound)
	w = anon.get(t, dl)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Cache-Control"), "public") {
		t.Fatalf("descarga pública: %d %v", w.Code, w.Header())
	}
}
