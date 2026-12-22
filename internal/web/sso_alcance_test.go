package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/store"
	"jighub/internal/totp"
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

	for _, p := range []string{"/orgs/equipo/seguir", "/orgs/equipo/patrocinar", "/orgs/equipo/ser-duena", "/orgs/equipo/responder-invitacion",
		"/orgs/equipo/peticiones-de-traspaso/00000000-0000-0000-0000-000000000001"} {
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
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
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
	// Con algo fuera de esta organización, tampoco el TOTP: otra forma de entrar, un rol en un proyecto ajeno o el espacio
	// personal de otra persona.
	nora := mustUser(t, e.env, "nora")
	closed := func(que string) {
		t.Helper()
		if w := e.do(t, http.MethodGet, "/ajustes/dos-pasos", nil, ses); w.Code != http.StatusSeeOther {
			t.Errorf("%s: %d", que, w.Code)
		}
	}
	e.sql(t, `INSERT INTO identities (user_id, provider, subject, login, email_verified, display_name, avatar_url) VALUES ($1, 'github', '7', 'nora-gh', false, '', '')`, nora.ID)
	closed("con GitHub ligado")
	e.sql(t, `DELETE FROM identities WHERE user_id = $1 AND provider = 'github'`, nora.ID)
	e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) VALUES ($1, 'ajeno', 'ajeno', 'otra-ajeno', 'private')`, otra.ID)
	e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) SELECT org_id, id, $1, 'reader' FROM projects WHERE jigd_project = 'otra-ajeno'`, nora.ID)
	closed("con un rol en un proyecto de otra organización")
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, nora.ID)
	e.sql(t, `INSERT INTO org_origins (organization_id, created_by, personal) VALUES ($1, $2, true)`, otra.ID, mustUser(t, e.env, "ana").ID)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'reader')`, otra.ID, nora.ID)
	closed("en el espacio personal de otra persona")
	e.sql(t, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, otra.ID, nora.ID)

	// Al activarlo se ven los códigos, sin los botones de cambiarlo.
	page := expect(t, e.do(t, http.MethodGet, "/ajustes/dos-pasos", nil, ses), 200, "Configura tu app")
	m := claveRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no apareció la clave: %.600s", page)
	}
	secret, err := totp.DecodeSecret(m[1])
	if err != nil {
		t.Fatal(err)
	}
	done := expect(t, e.do(t, http.MethodPost, "/ajustes/dos-pasos/confirmar", url.Values{"codigo": {totp.Code(secret, totp.Step(time.Now()))}}, ses), 200, "Tus códigos de recuperación")
	for _, boton := range []string{"Generar códigos nuevos", "Desactivar verificación en dos pasos"} {
		if strings.Contains(done, boton) {
			t.Errorf("la sesión de SSO ve «%s»", boton)
		}
	}
	expect(t, e.do(t, http.MethodGet, "/orgs/equipo/proyectos", nil, ses), 200)
}
