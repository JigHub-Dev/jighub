package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Lo desplegado se ve donde se mira (portada y tronco) y «Qué sale» reúne lo que falta; a un visitante, nada de eso.
func TestLoDesplegadoALaVistaYQueSale(t *testing.T) {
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
	post("/entornos/pruebas/desplegar", url.Values{"cambio": {"1"}})
	var id uuid.UUID
	if err := e.pool(t).QueryRow(context.Background(), "SELECT id FROM deployments WHERE tx = 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	post("/despliegues/"+id.String()+"/estado", url.Values{"estado": {"correcto"}})

	expect(t, e.get(t, base+"/entornos/pruebas/subida"), http.StatusOK, "Texto para pegar", "De @1 a @3")
	expect(t, e.get(t, base+"/entornos/pruebas/subida?despliegue="+id.String()), http.StatusOK, "Qué subió a pruebas")
	expect(t, e.get(t, base+"/entornos/pruebas/subida?desde=x"), http.StatusBadRequest, "número de cambio")
	expect(t, e.get(t, base+"/entornos/otro/subida"), http.StatusNotFound)
	expect(t, e.get(t, base+"/tronco"), http.StatusOK, "En pruebas")
	expect(t, e.get(t, base+"/"), http.StatusOK, "acerca-entornos")

	// El issue que cerró ese cambio dice en qué entornos está; a un visitante, no.
	post("/issues", url.Values{"titulo": {"El arreglo"}, "body": {"cuerpo"}})
	if _, err := e.pool(t).Exec(context.Background(),
		"UPDATE issues SET state = 'closed', close_reason = 'resolved', closed_at = now(), closed_by = 'ana', closed_by_tx = 1 WHERE title = 'El arreglo'"); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, base+"/issues/1"), http.StatusOK, "En pruebas")

	if _, err := e.pool(t).Exec(context.Background(), "UPDATE projects SET visibility = 'public' WHERE slug = 'jig'"); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h}
	if w := anon.get(t, base+"/entornos/pruebas/subida"); w.Code != http.StatusNotFound {
		t.Fatalf("un visitante vio la subida: %d", w.Code)
	}
	if b := body(anon.get(t, base+"/tronco")); strings.Contains(b, "En pruebas") {
		t.Fatalf("un visitante vio los entornos en el tronco")
	}
	if b := body(anon.get(t, base+"/issues/1")); strings.Contains(b, "En pruebas") {
		t.Fatalf("un visitante vio los entornos en el issue")
	}
}
