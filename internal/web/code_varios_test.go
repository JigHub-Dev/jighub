package web_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// «Cambiar varios archivos» (internal/web/code_varios.go): un solo cambio, todo o nada.

func variosForm(t *testing.T, accion string, cambios ...map[string]any) url.Values {
	t.Helper()
	b, err := json.Marshal(cambios)
	if err != nil {
		t.Fatal(err)
	}
	return url.Values{"accion": {accion}, "motivo": {"arregla varias cosas"}, "cambios": {string(b)}}
}

func TestVariosEntranEnUnSoloCambio(t *testing.T) {
	e, toy := newEdEnv(t)
	form := variosForm(t, "guardar",
		map[string]any{"orig": "a.go", "ruta": "pkg/a.go", "base": 2, "hash": edHash(edA2), "texto": edA1},
		map[string]any{"orig": "", "ruta": "nuevo.txt", "base": 2, "hash": "", "texto": "hola\n"},
		map[string]any{"orig": "README.md", "ruta": "README.md", "base": 2, "hash": edHash(edR1), "borrar": true},
	)
	expect(t, e.postForm(t, "/equipo/jig/varios", form), 200, `"href":"/equipo/jig/cambio/3"`)
	if n := toy.lands(); n != 1 {
		t.Fatalf("se esperaba un solo land y fueron %d", n)
	}
	tree := toy.trees[3]
	if tree["pkg/a.go"] != edA1 || tree["nuevo.txt"] != "hola\n" {
		t.Errorf("no entró lo escrito: %q", tree)
	}
	for _, p := range []string{"a.go", "README.md"} {
		if _, ok := tree[p]; ok {
			t.Errorf("%s debía haber salido del tronco", p)
		}
	}
}

func TestVariosConUnOriginalCambiadoNoGuardaNada(t *testing.T) {
	e, toy := newEdEnv(t)
	// a.go se abrió en @1 y luis lo cambió en @2; el otro archivo del cambio tampoco entra.
	form := variosForm(t, "guardar",
		map[string]any{"orig": "a.go", "ruta": "a.go", "base": 1, "hash": edHash(edA1), "texto": "package a\n"},
		map[string]any{"orig": "", "ruta": "nuevo.txt", "base": 1, "hash": "", "texto": "hola\n"},
	)
	b := expect(t, e.postForm(t, "/equipo/jig/varios", form), 409, `"choques"`, `"orig":"a.go"`, `"actual"`)
	if strings.Contains(b, `"href"`) {
		t.Error("con un choque no hay a dónde ir: nada entró")
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("con un choque no debe llegar nada a jig: %d", n)
	}
}

func TestVariosSinPermisoNoGuarda(t *testing.T) {
	e, toy := newEdEnv(t)
	e.cookie = nil
	form := variosForm(t, "guardar", map[string]any{"orig": "", "ruta": "nuevo.txt", "base": 2, "hash": "", "texto": "hola\n"})
	if w := e.postForm(t, "/equipo/jig/varios", form); w.Code == 200 {
		t.Errorf("POST sin sesión: %d %s", w.Code, body(w))
	}
	if w := e.get(t, "/equipo/jig/varios/archivo/a.go"); w.Code == 200 && strings.Contains(body(w), `"texto"`) {
		t.Errorf("sin sesión no se entrega el archivo por esta ruta: %d", w.Code)
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("sin sesión no debe llegar nada a jig: %d", n)
	}
}

// Ante una pisada, «Varios archivos» devuelve las rutas y al guardar otra vez con ellas entra.
func TestVariosPisadaPideGuardarOtraVez(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.clobber = true
	form := variosForm(t, "guardar", map[string]any{"orig": "a.go", "ruta": "a.go", "base": 2, "hash": edHash(edA2), "texto": "package a\n"})
	expect(t, e.postForm(t, "/equipo/jig/varios", form), 409, `"reemplazar":["a.go"]`, "vuelve a pulsar guardar")
	edNoCambio(t, toy, 2)
	form.Set("reemplazar", "a.go")
	expect(t, e.postForm(t, "/equipo/jig/varios", form), 200, `"href":"/equipo/jig/cambio/3"`)
}
