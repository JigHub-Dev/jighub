package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Quien no administra la instalación no lee nombres de variables de entorno en sus ajustes.
func TestSeguridadNoEnseñaVariablesAQuienNoAdministra(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: mustOrg(t, e).ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "beto")
	b := expect(t, e.get(t, "/ajustes/seguridad"), http.StatusOK, "no tiene configurado el inicio con GitHub ni Google")
	if strings.Contains(b, "JIGHUB_") {
		t.Error("la pantalla de seguridad enseña variables de entorno a quien no administra")
	}
}

// El único dueño que intenta salir se queda en Miembros, donde lee por qué.
func TestSalirSiendoElUnicoDuenoSeQuedaEnMiembros(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := mustUser(t, e, "ana")
	w := e.cpost(t, "/orgs/equipo/miembros/"+ana.ID.String()+"/quitar", nil)
	if w.Code != http.StatusSeeOther && w.Code != http.StatusOK {
		t.Fatalf("código %d", w.Code)
	}
	if to := w.Header().Get("Location"); to != "" && to != "/orgs/equipo/miembros" {
		t.Errorf("redirige a %q", to)
	}
}

// Quien abre una invitación teniendo cuenta entra y vuelve a ella, sin buscar el enlace otra vez.
func TestInvitacionOfreceEntrarYVolver(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := expect(t, e.cpost(t, "/orgs/equipo/invitaciones", url.Values{"rol": {"contributor"}}), http.StatusOK)
	tok := invitationRe.FindString(b)
	if tok == "" {
		t.Fatal("no salió el enlace de invitación")
	}
	e.cookie = nil
	w := e.get(t, "/invitacion/"+tok)
	expect(t, w, http.StatusOK, `href="/entrar"`)
	// El secreto del enlace no va en ninguna dirección de vuelta: la recuerda una galleta.
	if c := cookieOf(w, "jighub_volver"); c == nil || !c.HttpOnly || strings.Contains(w.Body.String(), "volver=") {
		t.Fatalf("galleta de vuelta %v", c)
	}
	if p, c := w.Header().Get("Referrer-Policy"), w.Header().Get("Cache-Control"); p != "strict-origin" || c != "no-store" {
		t.Fatalf("cabeceras: Referrer-Policy %q, Cache-Control %q", p, c)
	}
}

var invitationRe = regexp.MustCompile(`jh_inv_[0-9A-Za-z_-]+`)

// Tras rotar, el marcado como reemplazado es el viejo (el que se apaga), no el que se acaba de copiar.
func TestRotarMarcaElTokenViejo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"ci"}, "permiso": {"project.read"}, "dias": {"30"}}), http.StatusOK, "jh_pat_")
	id := rotateRe.FindStringSubmatch(expect(t, e.get(t, "/ajustes/tokens"), http.StatusOK))
	if id == nil {
		t.Fatal("no salió el botón de rotar")
	}
	b := expect(t, e.cpost(t, "/ajustes/tokens/"+id[1]+"/rotar", nil), http.StatusOK, "reemplazado")
	if strings.Count(b, "· reemplazado") != 1 {
		t.Error("solo uno de los dos está reemplazado")
	}
	if strings.Contains(b, "/ajustes/tokens/"+id[1]+"/rotar") {
		t.Error("el reemplazado no se vuelve a rotar")
	}
}

var rotateRe = regexp.MustCompile(`/ajustes/tokens/([0-9a-f-]{36})/rotar`)

// Una dirección mal escrita bajo un prefijo propio da la página de «no encontrado», con salida; la API no cambia.
func TestDireccionMalEscritaTieneSalida(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, path := range []string{"/ajustes/nada", "/admin/nada", "/orgs/equipo/nada"} {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		r.Header.Set("Accept", "text/html")
		r.AddCookie(e.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "No encontramos esa página") {
			t.Errorf("%s: %d %q", path, w.Code, w.Body.String()[:min(80, w.Body.Len())])
		}
	}
}
