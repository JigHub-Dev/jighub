package oauthsrv_test

import (
	"testing"

	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

// La aplicación de una cuenta suspendida no usa los tokens que ya tenía, no renueva y no se puede volver a autorizar.
func TestAplicacionDeDuenaSuspendidaQuedaCortada(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.beto, false, "project.read")
	access, refresh := e.pair(app, e.ana, "project.read", oauthsrv.Selection{All: true})
	if !e.valid(access) {
		t.Fatal("el token tenía que valer antes")
	}
	if err := e.q.SaveSuspension(e.ctx, store.SaveSuspensionParams{UserID: e.beto.ID, Reason: "prueba", Hidden: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	if e.valid(access) {
		t.Error("el token sigue valiendo")
	}
	if status, body := e.refresh(app, refresh); status == 200 {
		t.Errorf("se renovó: %v", body)
	}
	if _, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect,
		Scope: "project.read", State: "estado-1", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256"}); f == nil {
		t.Error("se puede autorizar")
	}
}
