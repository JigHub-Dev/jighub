package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
)

// viva dice si la sesión sigue abierta en la base. UserFor no sirve con las de SSO: solo las da desde su organización.
func (e *ssoEnv) viva(t *testing.T, token string) bool {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM sessions WHERE token_hash = $1 AND expires_at > now()`, auth.SessionHash(token)) == 1
}

// Quien manda en el proveedor de una organización puede entrar como la persona, y no pasa de esa organización.
func TestSSOSesionNoSaleDeSuOrganizacion(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ctx := context.Background()
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}

	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil {
		t.Fatalf("entrada SSO: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	nora := mustUser(t, e.env, "nora")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: nora.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}

	expect(t, e.do(t, http.MethodGet, "/orgs/equipo/proyectos", nil, ses), 200)
	// Lo que se pregunta antes de enviar un formulario (conserva.js): sin esto no se podría editar ni borrar nada.
	expect(t, e.do(t, http.MethodGet, "/ajustes/sesion", nil, ses), http.StatusNoContent)
	for _, p := range []string{"/proyectos", "/"} {
		if w := e.do(t, http.MethodGet, p, nil, ses); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orgs/equipo/proyectos" {
			t.Errorf("%s: %d %s", p, w.Code, w.Header().Get("Location"))
		}
	}
	for _, p := range []string{"/ajustes/seguridad", "/ajustes/tokens", "/ajustes/sesiones", "/orgs/otra/proyectos", "/nuevo"} {
		if w := e.do(t, http.MethodGet, p, nil, ses); w.Code != http.StatusSeeOther && w.Code != http.StatusNotFound {
			t.Errorf("%s se abre con una sesión de SSO de otra organización: %d", p, w.Code)
		}
	}
	form := url.Values{"nombre": {"CLI"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}}
	if w := e.do(t, http.MethodPost, "/ajustes/tokens", form, ses); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Errorf("crear un token de la cuenta: %d %s", w.Code, w.Header().Get("Location"))
	}

	for _, p := range []string{"/orgs/equipo/seguir", "/orgs/equipo/patrocinar", "/orgs/equipo/ser-duena"} {
		if w := e.do(t, http.MethodPost, p, url.Values{}, ses); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
			t.Errorf("%s es de la persona, no de la organización: %d %s", p, w.Code, w.Header().Get("Location"))
		}
	}

	// «Confirma que eres tú» no nombra la otra organización.
	conn := e.conn(t)
	conn2, err := e.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: otra.ID, Name: "IdP de Otra", Issuer: "https://otro.test", ClientID: "c",
		ClientSecretSealed: []byte("x"), AllowedDomains: []string{"otra.test"}, DefaultRole: "reader", AcceptedAmr: []string{}, SessionHours: conn.SessionHours, CreatedBy: conn.CreatedBy})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE sso_connections SET state = 'active' WHERE id = $1`, conn2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: nora.ID, Provider: auth.SSOProvider(conn2.ID), Subject: "nora-otra", Login: "nora", Email: nil, EmailVerified: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE sessions SET confirmed_at = NULL WHERE token_hash = $1`, auth.SessionHash(ses.Value)); err != nil {
		t.Fatal(err)
	}
	page := expect(t, e.do(t, http.MethodGet, "/ajustes/confirmar", nil, ses), 200, "inicio de sesión único de Equipo")
	if strings.Contains(page, "inicio de sesión único de Otra") {
		t.Error("la confirmación enseña la otra organización")
	}

	// La misma persona con una sesión suya (passkey, GitHub…) lo abre todo.
	own := e.loginAs(t, "nora")
	expect(t, e.do(t, http.MethodGet, "/orgs/otra/proyectos", nil, own), 200)
	expect(t, e.do(t, http.MethodGet, "/ajustes/seguridad", nil, own), 200)
}

// La organización exige dos pasos y la cuenta solo entra por su SSO: activa el TOTP desde esa sesión, y nada más.
func TestSSOAltaRecortadaConDosPasosObligatorios(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ctx := context.Background()
	if _, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: mustOrg(t, e.env).ID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	ses := cookieOf(e.flow(t, "/sso/"+ssoRef+"/entrar"), auth.CookieName)
	if ses == nil {
		t.Fatal("la entrada SSO no abrió sesión")
	}
	wall := expect(t, e.do(t, http.MethodGet, "/orgs/equipo/proyectos", nil, ses), http.StatusForbidden, "/ajustes/dos-pasos")
	if strings.Contains(wall, "Registrar una passkey") {
		t.Error("el muro ofrece registrar una passkey a una sesión de SSO")
	}
	expect(t, e.do(t, http.MethodGet, "/ajustes/dos-pasos", nil, ses), 200)
	expect(t, e.do(t, http.MethodPost, "/ajustes/dos-pasos/iniciar", url.Values{}, ses), http.StatusSeeOther)
	if n := e.count(t, `SELECT count(*) FROM user_totp WHERE user_id = $1`, mustUser(t, e.env, "nora").ID); n != 1 {
		t.Fatalf("alta del TOTP: %d", n)
	}
	if w := e.do(t, http.MethodGet, "/ajustes/seguridad", nil, ses); w.Code != http.StatusSeeOther {
		t.Errorf("las passkeys siguen cerradas: %d", w.Code)
	}
	// Con otra forma de entrar a su cuenta, tampoco el TOTP.
	if _, err := e.q.CreateIdentity(ctx, store.CreateIdentityParams{UserID: mustUser(t, e.env, "nora").ID, Provider: "github", Subject: "7", Login: "nora-gh"}); err != nil {
		t.Fatal(err)
	}
	if w := e.do(t, http.MethodGet, "/ajustes/dos-pasos", nil, ses); w.Code != http.StatusSeeOther {
		t.Errorf("con GitHub ligado se activa desde una sesión propia: %d", w.Code)
	}
}
