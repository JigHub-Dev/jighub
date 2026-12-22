package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): la pantalla pide identidad confirmada, es de mantenedores y no enseña el token.
func TestEnvioAGit(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	svc, _ := e.withOnboarding(t)
	svc.PushAllowPrivate = true
	svc.EnqueuePushMirror = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	const path, token = "/equipo/jig/ajustes/envio", "s3creto-de-prueba"
	form := url.Values{"url": {"http://127.0.0.1:9/x/copia.git"}, "rama": {"main"}, "token": {token}}
	saved := func() int { return e.cuenta(t, `SELECT count(*) FROM project_push_mirrors`) }
	// Sin nada con que confirmar no hay puerta (TestSinFactoresNoHayNadaQueConfirmar): la cuenta necesita un factor.
	e.activarTOTP(t)

	expect(t, e.get(t, path), 200, "sale de esta instalación", "Envío a git")

	recent := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")
	w := e.cpost(t, path, form)
	if b := body(w); w.Code != 200 || !strings.Contains(b, pideConfirmar) || strings.Contains(b, token) || saved() != 0 {
		t.Fatalf("sin confirmar: %d guardados %d", w.Code, saved())
	}

	e.addUser(t, "beto", "reader", false)
	e.cookie = e.sesionSinConfirmar(t, "beto")
	if w := e.get(t, path); w.Code != 403 && w.Code != 404 {
		t.Errorf("un lector no ve el envío: %d", w.Code)
	}

	e.cookie = recent
	expect(t, e.cpost(t, path, form), 303)
	if saved() != 1 {
		t.Fatal("no se guardó el destino")
	}
	page := expect(t, e.get(t, path), 200, "Apagar el envío", "Reintentar", "copia.git")
	if strings.Contains(page, token) {
		t.Error("la página enseña el token")
	}

	// Con la instalación apagada se sigue pudiendo apagar, y después la opción no aparece.
	svc.PushMirrorOff = true
	expect(t, e.get(t, path), 200, "Apagar el envío")
	expect(t, e.cpost(t, path+"/apagar", url.Values{}), 303)
	if saved() != 0 {
		t.Fatal("apagar no borró el destino")
	}
	if w := e.get(t, path); w.Code != 404 {
		t.Errorf("sin envío en la instalación: %d", w.Code)
	}
	if b := body(e.get(t, "/equipo/jig/ajustes")); strings.Contains(b, "Envío a git") {
		t.Error("la pestaña sigue apareciendo")
	}
}
