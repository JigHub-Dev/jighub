package web_test

import (
	"context"
	"strings"
	"testing"
)

// Mientras jig no confirma un cierre, el proyecto no se enseña como «privado» a secas.
func TestCierrePendienteSeVeEnElProyecto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.srv.Resync(ctx)
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE jigd_project = 'jig'`)
	if err := e.q.AddPendingClose(ctx, "jig"); err != nil {
		t.Fatal(err)
	}
	const aviso = "Privado en jighub; terminando de cerrarlo en jig"
	for _, path := range []string{"/equipo/jig/", "/equipo/jig/ajustes"} {
		if body := e.get(t, path).Body.String(); !strings.Contains(body, aviso) {
			t.Errorf("%s no avisa del cierre pendiente", path)
		}
	}
	e.sql(t, `DELETE FROM jig_pending_closes`)
	if w := e.get(t, "/equipo/jig/"); w.Code != 200 || strings.Contains(w.Body.String(), aviso) {
		t.Errorf("confirmado el cierre, sigue avisando o la portada falla: %d", w.Code)
	}
}
