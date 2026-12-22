package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/tokens"
)

func TestAutorizarTokenConSSOEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	_, tok, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: "portatil", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE organizations SET require_sso = true WHERE id = $1`, org.ID); err != nil {
		t.Fatal(err)
	}
	rows := func() (n int) {
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM sso_token_authorizations WHERE token_id = $1`, tok.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	page := "/orgs/equipo/autorizaciones"
	form := url.Values{"credencial": {tok.ID.String()}}

	expect(t, e.get(t, "/ajustes/sso"), 200, "SSO y tokens", "portatil", "Sin autorizar")
	// Sin sesión SSO no se autoriza.
	e.cpost(t, page, form)
	if rows() != 0 {
		t.Fatal("se autorizó sin sesión SSO")
	}

	verificarSSO(t, e, ana.ID, org.ID, nil)
	e.cpost(t, page, form)
	if rows() != 1 {
		t.Fatal("con sesión SSO se autoriza")
	}
	expect(t, e.get(t, page), 200, "Tus tokens en", "portatil", "Autorizado", "Retirar")

	// Retirar no pide sesión SSO.
	if _, err := e.pl.Exec(ctx, `UPDATE sessions SET sso_connection_id = NULL, sso_at = NULL WHERE user_id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, page+"/retirar", form)
	if rows() != 0 {
		t.Fatal("no se retiró")
	}
	for _, action := range []string{"sso.token.authorized", "sso.token.withdrawn"} {
		var n int
		if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, action).Scan(&n); err != nil || n != 1 {
			t.Errorf("falta %s en la auditoría", action)
		}
	}
}

// verificarSSO da a la organización una conexión activa (by: quién la creó), liga la identidad de la persona y deja sus
// sesiones abiertas como verificadas con ese SSO.
func verificarSSO(t *testing.T, e *env, user, org uuid.UUID, by *uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	var conn uuid.UUID
	if err := e.pl.QueryRow(ctx, `INSERT INTO sso_connections (org_id, issuer, client_id, client_secret_sealed, state, created_by) VALUES ($1, 'https://idp.example.com', 'c', '\x00', 'active', $2) RETURNING id`, org, by).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO identities (user_id, provider, subject) VALUES ($1, 'sso:' || $2::text, $3)`, user, conn.String(), user.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE sessions SET sso_connection_id = $2, sso_at = now() WHERE user_id = $1`, user, conn); err != nil {
		t.Fatal(err)
	}
}

// tokenDeAna crea un token de lectura de ana y devuelve su id.
func tokenDeAna(t *testing.T, e *env, name string) uuid.UUID {
	t.Helper()
	ana := mustUser(t, e, "ana")
	_, tok, err := tokens.New(e.pl, authz.New(e.q)).Create(context.Background(), accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: name, Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	return tok.ID
}

func exigirSSO(t *testing.T, e *env, org uuid.UUID) {
	t.Helper()
	if _, err := e.pl.Exec(context.Background(), `UPDATE organizations SET require_sso = true WHERE id = $1`, org); err != nil {
		t.Fatal(err)
	}
}

func TestSesionNacidaDelSSOSoloVeLoAutorizadoAqui(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	trabajo, casa := tokenDeAna(t, e, "llave-del-trabajo"), tokenDeAna(t, e, "llave-de-mi-casa")
	exigirSSO(t, e, org.ID)
	verificarSSO(t, e, ana.ID, org.ID, nil)
	page := "/orgs/equipo/autorizaciones"
	form := func(id uuid.UUID) url.Values { return url.Values{"credencial": {id.String()}} }
	rows := func(id uuid.UUID) int {
		return e.cuenta(t, `SELECT count(*) FROM sso_token_authorizations WHERE token_id = $1`, id)
	}
	e.cpost(t, page, form(trabajo))
	if rows(trabajo) != 1 {
		t.Fatal("con sesión propia y SSO se autoriza")
	}

	// La misma sesión, ahora como nacida del SSO de la organización.
	if _, err := e.pl.Exec(context.Background(), `UPDATE sessions SET sso_only_org_id = $2 WHERE user_id = $1`, ana.ID, org.ID); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, page), 200, "llave-del-trabajo", "Retirar", "solo se ve lo que ya está autorizado")
	if strings.Contains(b, "llave-de-mi-casa") {
		t.Error("una sesión nacida del SSO no lee el nombre de los demás tokens")
	}
	for _, path := range []string{"/ajustes/sso", "/ajustes/tokens"} {
		if w := e.get(t, path); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "llave-de") {
			t.Errorf("%s no es de esa sesión: %d", path, w.Code)
		}
	}
	e.cpost(t, page, form(casa))
	if rows(casa) != 0 {
		t.Fatal("una sesión nacida del SSO no autoriza otro token")
	}
	if w := e.cpost(t, page+"/retirar", form(casa)); w.Code != http.StatusNotFound {
		t.Errorf("para esa sesión el token no autorizado no existe: %d", w.Code)
	}
	e.cpost(t, page+"/retirar", form(trabajo))
	if rows(trabajo) != 0 {
		t.Fatal("lo autorizado aquí sí se puede retirar")
	}
	if b := expect(t, e.get(t, page), 200, "No hay nada autorizado"); strings.Contains(b, "llave-d") {
		t.Error("retirado, tampoco se ve su nombre")
	}
}

func TestAutorizarConSSOPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	id := tokenDeAna(t, e, "portatil")
	exigirSSO(t, e, org.ID)
	e.cookie = e.sesionSinConfirmar(t, "ana")
	verificarSSO(t, e, ana.ID, org.ID, nil)
	expect(t, e.cpost(t, "/orgs/equipo/autorizaciones", url.Values{"credencial": {id.String()}}), 200, pideConfirmar, "Volviendo a entrar")
	if e.cuenta(t, `SELECT count(*) FROM sso_token_authorizations`) != 0 {
		t.Fatal("se autorizó sin confirmar")
	}
}

func TestConsentimientoDiceDondeFaltaAutorizar(t *testing.T) {
	e, req := oauthSetup(t)
	exigirSSO(t, e, mustOrg(t, e).ID)
	expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), 200, `href="/orgs/equipo/autorizaciones"`, `target="_blank"`)
}

func TestAprobarUnaMaquinaDiceDondeFaltaAutorizar(t *testing.T) {
	e := newDeviceEnv(t)
	ana, carla := mustUser(t, e.env, "ana"), mustUser(t, e.env, "carla")
	// En la nube «exigir SSO» de empresa lo da una conexión creada por un administrador de la instalación.
	if _, err := e.pl.Exec(context.Background(), `UPDATE users SET is_instance_admin = true WHERE id = $1`, carla.ID); err != nil {
		t.Fatal(err)
	}
	exigirSSO(t, e.env, e.equipo.ID)
	verificarSSO(t, e.env, ana.ID, e.equipo.ID, &carla.ID)
	m := nuevaMaquina(t, "203.0.113.9")
	_, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, `href="/orgs/equipo/autorizaciones"`, `target="_blank"`)
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}}), 200,
		"Máquina conectada", `href="/orgs/equipo/autorizaciones"`, "Autorizar en Equipo")
	if e.cuenta(t, `SELECT count(*) FROM sso_token_authorizations`) != 0 {
		t.Fatal("aprobar no autoriza")
	}
}
