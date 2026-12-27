package oauthsrv_test

import (
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/oauthsrv"
)

// Si la base no deja revocar, /oauth/revoke no responde que sí ni lo apunta como revocado.
func TestRevocarSinPoderGuardarRespondeError(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	revoke := http.HandlerFunc(e.svc.HandleRevoke)
	access, refresh := e.pair(app, e.beto, "project.read", oauthsrv.Selection{All: true})
	for _, sql := range []string{
		`CREATE FUNCTION no_se_guarda() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no se guarda'; END $$`,
		`CREATE TRIGGER no_se_guarda BEFORE UPDATE ON oauth_tokens FOR EACH ROW WHEN (NEW.revoked_at IS NOT NULL) EXECUTE FUNCTION no_se_guarda()`,
	} {
		if _, err := e.pool.Exec(e.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for clase, tok := range map[string]string{"acceso": access, "refresco": refresh} {
		if status, body := e.post(revoke, url.Values{"token": {tok}, "client_id": {app.ClientID}}); status < 500 {
			t.Errorf("%s: %d %v", clase, status, body)
		}
	}
	if !e.valid(access) {
		t.Error("el token seguía vigente")
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, audit.OAuthTokenRevoked).Scan(&n); err != nil || n != 0 {
		t.Errorf("no debe constar como revocado: %d %v", n, err)
	}
}
