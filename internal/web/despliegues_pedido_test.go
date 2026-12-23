package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// Un pedido abierto deja ver lo que entra, y un entorno se bloquea y se desbloquea desde su página.
func TestPedidoAbiertoYBloqueo(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.cpost(t, base+path, form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	post("/ajustes/entornos", url.Values{"nombre": {"produccion"}, "quien": {"entran"}, "aprobacion": {"1"}, "nuevo": {"1"}})
	post("/entornos/produccion/desplegar", url.Values{"cambio": {"3"}})
	expect(t, e.get(t, base+"/entornos/produccion"), http.StatusOK, "Ver lo que entra", "/entornos/produccion/subida?hasta=@3", "Bloquear el entorno")

	post("/entornos/produccion/bloquear", url.Values{"motivo": {"mirando un fallo"}})
	expect(t, e.get(t, base+"/entornos/produccion"), http.StatusOK, "Bloqueado", "mirando un fallo", "Desbloquear")
	post("/entornos/produccion/desbloquear", url.Values{})
	expect(t, e.get(t, base+"/entornos/produccion"), http.StatusOK, "Bloquear el entorno")
}

// En el campo del pedido vale un @N, la etiqueta de una versión publicada o latest.
func TestPedirDesplieguePorVersion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.cpost(t, base+path, form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	if w := e.postForm(t, base+"/versiones", url.Values{"etiqueta": {"v1"}, "cambio": {"2"}, "accion": {"publicar"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	for name, asked := range map[string]string{"pruebas": "latest", "produccion": "v1"} {
		post("/ajustes/entornos", url.Values{"nombre": {name}, "quien": {"entran"}, "nuevo": {"1"}})
		post("/entornos/"+name+"/desplegar", url.Values{"cambio": {asked}})
		var tx int64
		if err := e.pool(t).QueryRow(context.Background(), "SELECT d.tx FROM deployments d JOIN environments e ON e.id = d.environment_id WHERE e.name = $1", name).Scan(&tx); err != nil {
			t.Fatal(asked, err)
		}
		if tx != 2 {
			t.Errorf("%s: @%d", asked, tx)
		}
	}
}
