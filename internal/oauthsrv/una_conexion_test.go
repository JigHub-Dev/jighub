package oauthsrv_test

// Canjear y refrescar con un pool de una conexión, también cuando se rechaza: nada pide otra con la fila del código o del token
// tomada.

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

func TestCanjeYRefrescoConUnaSolaConexion(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	otra, _ := e.newApp(e.cora, false, "project.read")
	pc := e.pool.Config()
	pc.MaxConns, pc.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(e.ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	svc := oauthsrv.New(one, authz.New(store.New(db.Joined{Pool: one})), "https://hub.example.com")
	token := svc.TokenRoute(http.NotFoundHandler())
	post := func(what string, want int, form url.Values) map[string]any {
		t.Helper()
		status, body := e.post(token, form)
		if n := one.Stat().CanceledAcquireCount(); n > 0 {
			t.Fatalf("%s: pidió una segunda conexión (%d esperas vencidas; respondió %d)", what, n, status)
		}
		if status != want {
			t.Fatalf("%s: %d %v, se esperaba %d", what, status, body, want)
		}
		return body
	}
	canje := func(client, code, check string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "client_id": {client}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {check}}
	}
	code := func() string { return e.code(app, e.beto, "project.read", oauthsrv.Selection{All: true}) }
	refresh := func(client, raw string) url.Values {
		return url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {raw}}
	}

	post("código de otra aplicación", 400, canje(otra.ClientID, code(), verifier))
	post("verifier equivocado", 400, canje(app.ClientID, code(), verifier+"x"))
	good := code()
	first := post("canje", 200, canje(app.ClientID, good, verifier))["refresh_token"].(string)
	post("refresco de otra aplicación", 400, refresh(otra.ClientID, first))
	post("refresco", 200, refresh(app.ClientID, first))
	post("código reutilizado", 400, canje(app.ClientID, good, verifier))

	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM audit_events WHERE action = $1`, audit.OAuthTokenRejected).Scan(&n); err != nil || n != 3 {
		t.Errorf("rechazos auditados: %d (%v), se esperaban 3", n, err)
	}
}
