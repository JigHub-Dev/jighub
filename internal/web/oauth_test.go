package web_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

const (
	oauthBack     = "https://panel.example.com/retorno"
	oauthVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
)

// oauthSetup deja a ana con sesión y una aplicación pública suya, y devuelve los parámetros de una autorización correcta.
func oauthSetup(t *testing.T) (*env, url.Values) {
	t.Helper()
	e := newEnv(t)
	e.login(t)
	ana := mustUser(t, e, "ana")
	if _, err := e.q.CreateOAuthApp(context.Background(), store.CreateOAuthAppParams{ClientID: "jhc_panel", Name: "Panel de revisión",
		OwnerUserID: &ana.ID, RedirectUris: []string{oauthBack}, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(oauthVerifier))
	return e, url.Values{"response_type": {"code"}, "client_id": {"jhc_panel"}, "redirect_uri": {oauthBack}, "scope": {"project.read"},
		"state": {"abc123"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
}

func without(v url.Values, keys ...string) url.Values {
	out := url.Values{}
	for k, x := range v {
		out[k] = x
	}
	for _, k := range keys {
		out.Del(k)
	}
	return out
}

func TestOAuthConsentShowsTheAppAndWhereItReturns(t *testing.T) {
	e, req := oauthSetup(t)
	w := e.get(t, "/oauth/authorize?"+req.Encode())
	b := expect(t, w, http.StatusOK, "Autorizar «Panel de revisión»", "panel.example.com", "Lo que podrá hacer")
	// Con no-referrer el navegador manda «Origin: null» al enviar el formulario y el consentimiento se rechazaba siempre.
	if p := w.Header().Get("Referrer-Policy"); p != "same-origin" {
		t.Errorf("Referrer-Policy del consentimiento: %q", p)
	}
	if strings.Contains(b, "Sin verificar") {
		t.Error("una aplicación con dueño no lleva la marca de sin verificar")
	}
}

func TestOAuthSelfRegisteredClientIsMarkedUnverified(t *testing.T) {
	e, req := oauthSetup(t)
	if _, err := e.q.CreateOAuthApp(context.Background(), store.CreateOAuthAppParams{ClientID: "jhc_solo", Name: "Cliente MCP", Dynamic: true,
		RedirectUris: []string{oauthBack}, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	req.Set("client_id", "jhc_solo")
	expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), http.StatusOK, "Sin verificar")
}

func TestOAuthForeignRedirectURINeverRedirects(t *testing.T) {
	e, req := oauthSetup(t)
	req.Set("redirect_uri", "https://evil.example.com/retorno")
	for _, w := range []*httptest.ResponseRecorder{e.get(t, "/oauth/authorize?"+req.Encode()), e.cpost(t, "/oauth/authorize", req)} {
		expect(t, w, http.StatusBadRequest, "No se puede autorizar")
		if loc := w.Header().Get("Location"); loc != "" {
			t.Errorf("no se redirige a una dirección que la aplicación no registró: %s", loc)
		}
	}
}

func TestOAuthWithoutPKCEReturnsTheErrorToTheApp(t *testing.T) {
	e, req := oauthSetup(t)
	w := e.get(t, "/oauth/authorize?"+without(req, "code_challenge", "code_challenge_method").Encode())
	body := expect(t, w, http.StatusBadRequest, "No se puede autorizar", "panel.example.com", "code_challenge")
	if !strings.Contains(body, "error=invalid_request") || strings.Contains(body, "code=") {
		t.Errorf("el enlace lleva el error a la aplicación y ningún código")
	}
	noSalta(t, w)
	// El mismo error al enviar el formulario (con sesión y CSRF) sí vuelve a la aplicación.
	to := salida(t, e.cpost(t, "/oauth/authorize", without(req, "code_challenge", "code_challenge_method")))
	if loc, err := url.Parse(to); err != nil || loc.Host != "panel.example.com" || loc.Query().Get("error") != "invalid_request" {
		t.Errorf("con el formulario: %s", to)
	}
}

func noSalta(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Header().Get("Location") != "" || w.Header().Get("Refresh") != "" {
		t.Errorf("abrir la dirección no puede llevar solo a otro sitio: Location %q, Refresh %q", w.Header().Get("Location"), w.Header().Get("Refresh"))
	}
}

// Ataque: registrar una aplicación cuyo retorno es el sitio del atacante y repartir la dirección sin `response_type` para usar
// jighub de trampolín.
func TestOAuthNoEsUnaRedireccionAbierta(t *testing.T) {
	e, _ := oauthSetup(t)
	if _, err := e.q.CreateOAuthApp(context.Background(), store.CreateOAuthAppParams{ClientID: "jhc_trampa", Name: "Trampa", Dynamic: true,
		RedirectUris: []string{"https://evil.example.com/entra"}, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []url.Values{
		{"client_id": {"jhc_trampa"}},
		{"client_id": {"jhc_trampa"}, "redirect_uri": {"https://evil.example.com/entra"}},
		{"client_id": {"jhc_trampa"}, "response_type": {"code"}, "state": {"x"}},
		{"client_id": {"jhc_trampa"}, "response_type": {"token"}},
	} {
		anon := e.anon(t, "/oauth/authorize?"+q.Encode())
		signed := e.get(t, "/oauth/authorize?"+q.Encode())
		for _, w := range []*httptest.ResponseRecorder{anon, signed} {
			expect(t, w, http.StatusBadRequest, "evil.example.com")
			noSalta(t, w)
		}
	}
}

func TestOAuthAuthorizationCodeWorksOnce(t *testing.T) {
	e, req := oauthSetup(t)
	form := without(req)
	form.Set("decision", "allow")
	form.Set("alcance", "todo")
	// La respuesta al consentimiento no es una redirección: Chromium la cortaría por form-action.
	to := salida(t, e.cpost(t, "/oauth/authorize", form))
	loc, err := url.Parse(to)
	if err != nil || !strings.HasPrefix(to, oauthBack+"?") || loc.Query().Get("code") == "" || loc.Query().Get("state") != "abc123" {
		t.Fatalf("consentir: %s", to)
	}
	form.Set("decision", "deny")
	if to := salida(t, e.cpost(t, "/oauth/authorize", form)); !strings.HasPrefix(to, oauthBack+"?") || !strings.Contains(to, "error=access_denied") {
		t.Fatalf("cancelar: %s", to)
	}
	redeem := func() *httptest.ResponseRecorder {
		body := url.Values{"grant_type": {"authorization_code"}, "client_id": {"jhc_panel"}, "code": {loc.Query().Get("code")},
			"redirect_uri": {oauthBack}, "code_verifier": {oauthVerifier}}
		r := httptest.NewRequest(http.MethodPost, origin+"/oauth/token", strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return rec
	}
	expect(t, redeem(), http.StatusOK, "access_token", "jh_oat_")
	expect(t, redeem(), http.StatusBadRequest, "invalid_grant")
}

func TestOAuthRegistrationClosedByDefault(t *testing.T) {
	e := newEnv(t)
	meta := expect(t, e.anon(t, "/.well-known/oauth-authorization-server"), http.StatusOK, "authorization_endpoint")
	if strings.Contains(meta, "registration_endpoint") {
		t.Error("cerrado no se anuncia registration_endpoint")
	}
	r := httptest.NewRequest(http.MethodPost, origin+"/oauth/register", strings.NewReader(`{"client_name":"x","redirect_uris":["https://a.example.com/cb"]}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	expect(t, w, http.StatusForbidden, "cerrado", "/ajustes/desarrollador/aplicaciones")
}

func TestOAuthBlockedConsentAsksAnOwnerToApprove(t *testing.T) {
	e, req := oauthSetup(t)
	ctx := context.Background()
	other, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "otra", DisplayName: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jhc_ajena", Name: "Ajena", OwnerUserID: &other.ID,
		RedirectUris: []string{oauthBack}, Scopes: []string{"project.read"}}); err != nil {
		t.Fatal(err)
	}
	org := mustOrg(t, e)
	expect(t, e.cpost(t, "/orgs/equipo/aplicaciones/politica", url.Values{"exigir": {"si"}}), http.StatusSeeOther)
	req.Set("client_id", "jhc_ajena")
	expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), http.StatusOK, "Pedir aprobación")

	ask := without(req)
	ask.Set("organizacion", org.ID.String())
	w := e.cpost(t, "/oauth/authorize/solicitar", ask)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/oauth/authorize?") {
		t.Fatalf("solicitar: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.get(t, w.Header().Get("Location")), http.StatusOK, "Ya la pediste")
	expect(t, e.get(t, "/orgs/equipo/aplicaciones"), http.StatusOK, "Solicitudes pendientes", "Ajena", "@ana")
}

func TestOAuthConsentMarksThirdPartyApps(t *testing.T) {
	e, req := oauthSetup(t)
	for _, admin := range []bool{false, true} {
		if _, err := e.pool(t).Exec(context.Background(), `UPDATE users SET is_instance_admin = $1 WHERE handle = 'ana'`, admin); err != nil {
			t.Fatal(err)
		}
		b := expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), http.StatusOK, "Autorizar «Panel de revisión»")
		if strings.Contains(b, "No es de jighub") == admin {
			t.Errorf("con administradora=%v la marca de terceros está mal", admin)
		}
	}
}

// Sin proyectos propios, el consentimiento de una aplicación no trae marcado «Todo»; con uno, como siempre.
func TestOAuthSinProyectosNoPremarcaTodo(t *testing.T) {
	e, req := oauthSetup(t)
	nueva, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nueva", DisplayName: "nueva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nueva.ID)
	pantalla := func() string {
		return expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), http.StatusOK, "Lo que podrá hacer")
	}
	if b := pantalla(); marcado(b, "alcance", "todo") || !marcado(b, "alcance", "algunos") || len(marcados(b)) != 0 {
		t.Error("sin proyectos, «Todo» o algún permiso viene marcado")
	}
	org, err := e.q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: "suya", Name: "Suya"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: org.ID, UserID: nueva.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: org.ID, Slug: "mio", Name: "mio", JigdProject: "mio", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if b := pantalla(); !marcado(b, "alcance", "todo") {
		t.Error("con un proyecto, «Todo» sigue marcado como antes")
	}
}
