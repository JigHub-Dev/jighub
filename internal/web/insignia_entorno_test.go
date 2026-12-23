package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// La insignia de un entorno solo existe si se publica y el proyecto se ve sin cuenta.
func TestInsigniaDeEntorno(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig"
	save := url.Values{"nombre": {"produccion"}, "quien": {"entran"}, "nuevo": {"1"}, "insignia": {"1"}, "variables": {"REGION=us-east-1"}}
	if w := e.cpost(t, base+"/ajustes/entornos", save); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d", w.Code)
	}
	expect(t, e.get(t, base+"/entornos/produccion"), http.StatusOK, "REGION", "us-east-1", "/insignia/entorno/produccion.svg")

	anon := &env{h: e.h}
	expect(t, anon.get(t, base+"/insignia/entorno/produccion.svg"), http.StatusNotFound)
	if _, err := e.pool(t).Exec(context.Background(), "UPDATE projects SET visibility = 'public' WHERE slug = 'jig'"); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, base+"/insignia/entorno/produccion.svg"), http.StatusOK, "nada todavía")
	expect(t, anon.get(t, base+"/insignia/entorno/otro.svg"), http.StatusNotFound)
}
