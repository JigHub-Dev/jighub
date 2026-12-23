package web_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Sin sesión, el enlace de un aviso lleva a entrar y de vuelta, igual exista o no lo pedido.
func TestAvisoSinSesionVaAEntrarExistaONo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-oculta", Name: "Oculta", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "qx-secreto", Name: "Secreto", JigdProject: "qx-secreto", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	names := strings.NewReplacer("qx-oculta", "qx-nada", "qx-secreto", "qx-ficticio")
	anon := &env{h: e.h, q: e.q}
	const p = "/qx-oculta/qx-secreto"
	for _, path := range []string{p + "/", p + "/issues/1?de_aviso=c-1a", p + "/cambio/1", p + "/preguntas?contestar=a&opcion=1", "/orgs/qx-oculta/miembros"} {
		if !strings.Contains(path, "de_aviso") {
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			path += sep + "de_aviso=1"
		}
		h, m := anon.get(t, path), anon.get(t, names.Replace(path))
		if h.Code != http.StatusSeeOther || m.Code != h.Code || !strings.HasPrefix(h.Header().Get("Location"), "/entrar?volver=") {
			t.Errorf("%s: %d %q; lo inexistente: %d", path, h.Code, h.Header().Get("Location"), m.Code)
			continue
		}
		for _, k := range []string{"Content-Type", "Cache-Control", "Location", "Set-Cookie"} {
			if a, b := names.Replace(h.Header().Get(k)), m.Header().Get(k); a != b {
				t.Errorf("%s, cabecera %s: %q; lo inexistente: %q", path, k, a, b)
			}
		}
		if names.Replace(body(h)) != body(m) {
			t.Errorf("%s: el cuerpo se distingue del de lo inexistente", path)
		}
	}
	// El ancla vuelve como ancla y la marca no vuelve.
	want := "/entrar?volver=" + url.QueryEscape(p+"/issues/1#c-1a")
	if got := anon.get(t, p+"/issues/1?de_aviso=c-1a").Header().Get("Location"); got != want {
		t.Errorf("con ancla: %q; se esperaba %q", got, want)
	}
	// La redirección de la barra final no se come la marca.
	if got := anon.get(t, p+"?de_aviso=1").Header().Get("Location"); !strings.Contains(got, "de_aviso=1") {
		t.Errorf("sin la barra final: %q", got)
	}
}

// Con la marca tampoco se sale de esta web, y el ancla que no lo parece se descarta.
func TestAvisoSinSesionSoloVuelveARutasPropias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	for _, bad := range []string{"//otro.example", "/%5Cotro.example", "/a%09/otro.example"} {
		to := anon.get(t, bad+"/x?de_aviso=1").Header().Get("Location")
		if strings.HasPrefix(to, "//") || strings.Contains(to, "://") || strings.HasPrefix(to, "/entrar?volver=%2F%2F") ||
			strings.Contains(to, "%5C") && strings.HasPrefix(to, "/entrar") || strings.Contains(to, "%09") && strings.HasPrefix(to, "/entrar") {
			t.Errorf("%q lleva a %q", bad, to)
		}
	}
	for _, frag := range []string{"//otro.example", "https://otro.example", "a%0d%0aX:1"} {
		want := "/entrar?volver=" + url.QueryEscape("/equipo/jig/issues")
		if got := anon.get(t, "/equipo/jig/issues?de_aviso="+frag).Header().Get("Location"); got != want {
			t.Errorf("ancla %q: %q; se esperaba %q", frag, got, want)
		}
	}
}

// Quien tiene sesión ve lo de siempre, y quien no, sigue viendo sin ella lo público.
func TestAvisoNoCambiaLoQueYaSeVe(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	clean := func(w *httptest.ResponseRecorder) string { return pageNonce.ReplaceAllString(body(w), "") }
	const issues = "/equipo/jig/issues"
	e.get(t, issues) // la primera visita puede traer algo que no se repite
	plain, marked := e.get(t, issues), e.get(t, issues+"?de_aviso=c-1a")
	if plain.Code != http.StatusOK || marked.Code != http.StatusOK || clean(plain) != clean(marked) {
		t.Errorf("con sesión: %d y %d; la página tiene que ser la misma", plain.Code, marked.Code)
	}
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, issues), http.StatusNotFound, "Entra para verlo")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	if w := anon.get(t, issues+"?de_aviso=1"); w.Code != http.StatusOK || w.Header().Get("Location") != "" {
		t.Errorf("público y sin sesión: %d %q", w.Code, w.Header().Get("Location"))
	}
}

// Lo que pide sesión sin pasar por «no encontrada» también vuelve sin la marca y con su ancla.
func TestAvisoAUnaPantallaConSesionVuelveConElAncla(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	r := httptest.NewRequest(http.MethodGet, origin+"/preguntas?de_aviso=p-abc", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Fatalf("a entrar: %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, c := range w.Result().Cookies() {
		if c.Name != "jighub_volver" {
			continue
		}
		if to, err := base64.RawURLEncoding.DecodeString(c.Value); err != nil || string(to) != "/preguntas#p-abc" {
			t.Errorf("recordó %q (%v)", to, err)
		}
		return
	}
	t.Error("no recordó adónde volver")
}
