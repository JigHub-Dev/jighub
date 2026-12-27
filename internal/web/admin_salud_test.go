package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/salud"
	"jighub/internal/store"
)

func TestAdminEnsenaLasComprobaciones(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	e.srv.SetHealth(&salud.Vigia{Pool: e.pl, Disco: func() (int, error) { return 93, nil }})
	page := expect(t, e.get(t, "/admin"), 200, "Comprobaciones", "Ocupado al 93 %.", "Qué ocupa sitio", "Nadie recibe estos avisos")
	if strings.Contains(page, "PostgreSQL no responde") {
		t.Error("la base responde")
	}
	expect(t, e.get(t, "/admin/avisos"), 200, "Cola de trabajos", "correo a quien administra y webhook")
	expect(t, e.cpost(t, "/admin/avisos/disco", url.Values{"webhook": {"1"}, "horas": {"2"}}), 303)
	expect(t, e.get(t, "/admin/avisos"), 200, "silenciada hasta el")
	expect(t, e.cpost(t, "/admin/avisos/disco", url.Values{"para": {"nadie"}}), 400, "no lo es")
	if w := e.cpost(t, "/admin/avisos/no-hay", url.Values{}); w.Code != 404 {
		t.Errorf("clave desconocida: %d", w.Code)
	}
}
