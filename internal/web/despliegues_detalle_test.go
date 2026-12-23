package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"
)

// La página de un despliegue cuenta cómo va y lo que le pasó; a un visitante no existe.
func TestPaginaDeUnDespliegue(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.cpost(t, base+path, form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	post("/ajustes/entornos", url.Values{"nombre": {"pruebas"}, "quien": {"entran"}, "nuevo": {"1"}})
	post("/entornos/pruebas/desplegar", url.Values{"cambio": {"1"}, "nota": {"primera subida"}})
	var id uuid.UUID
	if err := e.pool(t).QueryRow(context.Background(), "SELECT id FROM deployments WHERE tx = 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	page := base + "/despliegues/" + id.String()
	expect(t, e.get(t, page), http.StatusOK, "Lo que le pasó", "primera subida", "Marcar en curso")
	expect(t, e.get(t, base+"/entornos"), http.StatusOK, "/equipo/entornos", page)
	post("/despliegues/"+id.String()+"/estado", url.Values{"estado": {"correcto"}})
	expect(t, e.get(t, page), http.StatusOK, "Qué subió")
	expect(t, e.get(t, "/orgs/equipo/entornos"), http.StatusOK, "pruebas")

	if _, err := e.pool(t).Exec(context.Background(), "UPDATE projects SET visibility = 'public' WHERE slug = 'jig'"); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h}
	expect(t, anon.get(t, page), http.StatusNotFound)
}
