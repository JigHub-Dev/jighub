package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

// «Traer lo nuevo» (aldia.go), con la seguridad por filas puesta: bea, de «acme», derivó equipo/jig en @2 y el original va en @3.

// landed son los `land` que el jigd de juguete dio por entrados.
func landed() []map[string]any {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	return append([]map[string]any(nil), lastJigd.lands...)
}

func behind(t *testing.T, mine string) *deriveEnv {
	t.Helper()
	e := newDeriveEnv(t)
	e.forked(t, "2")
	tree(map[string]string{"jig:2:a.go": "x\n", "jig:3:a.go": "z\n", "acme.jig-bea:3:a.go": mine})
	return e
}

var upToThree = url.Values{"desde": {"2"}, "hasta": {"3"}}

func TestTraerLoNuevoEntraComoUnSoloCambio(t *testing.T) {
	e := behind(t, "x\n")
	expect(t, e.get(t, "/acme/jig-bea/derivados"), 200, "El original va 1 cambio por delante.", `href="/acme/jig-bea/traer"`)
	// a.go está en la zona «nucleo» del jigd de juguete: antes de pulsar se dice que no entra directo.
	expect(t, e.get(t, "/acme/jig-bea/traer"), 200, "a.go", "zona protegida nucleo", "Pedir aprobación para traer hasta @3", `href="/equipo/jig/cambio/3"`, `href="/equipo/jig/comparar/@2..@3"`)
	if n := len(landed()); n != 0 {
		t.Fatalf("mirar no entra nada: %d", n)
	}
	w := e.cpost(t, "/acme/jig-bea/traer", upToThree)
	expect(t, w, 303)
	if to := w.Header().Get("Location"); to != "/acme/jig-bea/cambio/4" {
		t.Fatalf("traer: %s", to)
	}
	got := landed()
	if len(got) != 1 || got[0]["project"] != "acme.jig-bea" || got[0]["motive"] != "Trae @2..@3 de equipo/jig" {
		t.Fatalf("land: %v", got)
	}
	// Repetir el mismo botón no entra otra vez.
	w = e.cpost(t, "/acme/jig-bea/traer", upToThree)
	expect(t, w, 303)
	if to := w.Header().Get("Location"); to != "/acme/jig-bea/traer" || len(landed()) != 1 {
		t.Fatalf("repetir: %s, %d", to, len(landed()))
	}
	expect(t, e.get(t, "/acme/jig-bea/traer"), 200, "Ya tienes todo lo del original")
	unseen(t, expect(t, e.get(t, "/acme/jig-bea/derivados"), 200), "por delante")
}

func TestTraerConChoqueNoEntraNada(t *testing.T) {
	e := behind(t, "w\n")
	page := expect(t, e.get(t, "/acme/jig-bea/traer"), 200, "Choca en 1 archivo", "a.go", "…/archivo/@3/RUTA")
	if strings.Contains(page, "raer hasta @3") {
		t.Error("con un choque no hay botón")
	}
	w := e.cpost(t, "/acme/jig-bea/traer", upToThree)
	expect(t, w, 303)
	if n := len(landed()); n != 0 {
		t.Fatalf("con choque no entra nada: %d", n)
	}
}

// El original pasa a privado después de mirar: al pulsar no entra nada y la página no dice nada más de él.
func TestTraerDeUnOriginalQueSeVolvioPrivado(t *testing.T) {
	e := behind(t, "x\n")
	expect(t, e.get(t, "/acme/jig-bea/traer"), 200, "raer hasta @3")
	e.visibility(t, e.origin, "private")
	w := e.cpost(t, "/acme/jig-bea/traer", upToThree)
	expect(t, w, 303)
	if n := len(landed()); n != 0 {
		t.Fatalf("no debía entrar nada: %d", n)
	}
	page := expect(t, e.get(t, "/acme/jig-bea/traer"), 200, "No hay un original del que traer", "que ya no lo puedas leer")
	unseen(t, page, "equipo/jig", `href="/equipo/jig`, "a.go")
	unseen(t, expect(t, e.get(t, "/acme/jig-bea/derivados"), 200), "por delante", "equipo/jig")
}

// El permiso de escritura se pierde entre ver y pulsar.
func TestTraerSinPermisoYaNoEntra(t *testing.T) {
	e := behind(t, "x\n")
	expect(t, e.get(t, "/acme/jig-bea/traer"), 200, "raer hasta @3")
	bea := mustUser(t, e.env, "bea")
	for _, sql := range []string{`DELETE FROM project_roles WHERE user_id = $1`, `DELETE FROM org_members WHERE user_id = $1`} {
		if _, err := e.pl.Exec(context.Background(), sql, bea.ID); err != nil {
			t.Fatal(err)
		}
	}
	if w := e.cpost(t, "/acme/jig-bea/traer", upToThree); w.Code < 400 && w.Header().Get("Location") == "/acme/jig-bea/cambio/4" {
		t.Errorf("entró sin permiso: %d", w.Code)
	}
	if n := len(landed()); n != 0 {
		t.Fatalf("no debía entrar nada: %d", n)
	}
}
