package oauthsrv_test

import (
	"errors"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/oauthsrv"
)

// Si no se puede contar quién usa una aplicación, no se dice que no la usa nadie: su dueño la borraría creyéndolo.
func TestSinPoderContarNoSonCeroPersonas(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.ana, true, "project.read")
	if _, err := e.pool.Exec(e.ctx, "ALTER TABLE oauth_grants RENAME TO oauth_grants_fuera"); err != nil {
		t.Fatal(err)
	}
	who := e.caller(e.ana)
	if _, n, err := e.svc.App(e.ctx, who, app.ID); err != nil || n >= 0 {
		t.Errorf("la ficha: %d %v", n, err)
	}
	rows, err := e.svc.AppsOf(e.ctx, who, oauthsrv.Owner{UserID: e.ana.ID})
	if err != nil || len(rows) != 1 || rows[0].Users >= 0 {
		t.Errorf("la lista: %+v %v", rows, err)
	}
}

// Un fallo al leer la aplicación no es «no existe»: quien la gestiona creería que se borró.
func TestAplicacionQueNoSePuedeLeerNoEsInexistente(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.ana, true, "project.read")
	if _, err := e.pool.Exec(e.ctx, "ALTER TABLE oauth_apps RENAME TO oauth_apps_fuera"); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.svc.App(e.ctx, e.caller(e.ana), app.ID)
	var said *accounts.Error
	if err == nil || errors.As(err, &said) && said.Kind == accounts.KindNotFound {
		t.Errorf("sin poder leer: %v", err)
	}
}
