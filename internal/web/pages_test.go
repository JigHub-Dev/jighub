package web_test

import (
	"context"
	"jighub/internal/codesearch"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnonymousIsSentToSetupThenLogin(t *testing.T) {
	e := newEnv(t)
	w := e.get(t, "/proyectos")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/registro" {
		t.Fatalf("sin usuarios debe ir a /registro: %d %q", w.Code, w.Header().Get("Location"))
	}
	e.login(t)
	e.cookie = nil
	w = e.get(t, "/proyectos")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Fatalf("con dueño y sin sesión debe ir a /entrar: %d %q", w.Code, w.Header().Get("Location"))
	}
	// Un proyecto privado no manda a entrar: es un 404 que ofrece hacerlo y volver.
	expect(t, e.get(t, "/equipo/jig/"), http.StatusNotFound, "Entra para verlo", `href="/entrar?volver=%2Fequipo%2Fjig%2F"`)
}

func TestProjectPagesShowRealStateFromJigd(t *testing.T) {
	e := newEnv(t)
	e.login(t)

	w := e.get(t, "/proyectos")
	if w.Code != 200 || !strings.Contains(body(w), "/equipo/jig") {
		t.Fatalf("lista de proyectos: %d", w.Code)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self' 'nonce-") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("CSP inesperada: %q", csp)
	}

	h := body(e.get(t, "/equipo/jig/"))
	if strings.Contains(h, "<script>alert") {
		t.Fatal("el README no se sanea")
	}
	if !strings.Contains(h, "<h2 id=\"u-hola\">Hola</h2>") {
		t.Fatal("falta el README renderizado")
	}
	w = e.get(t, "/equipo/jig/arbol/")
	b := body(w)
	if w.Code != 200 || !strings.Contains(b, "src/") || !strings.Contains(b, "@3") || !strings.Contains(b, "@1") {
		t.Fatalf("código: %d %s", w.Code, b[:min(len(b), 400)])
	}

	w = e.get(t, "/equipo/jig/tronco")
	b = body(w)
	for _, want := range []string{"reversión de @2", "primero", "probado", "revertido"} {
		if !strings.Contains(b, want) {
			t.Errorf("tronco: falta %q", want)
		}
	}

	w = e.get(t, "/equipo/jig/cambio/2")
	b = body(w)
	if w.Code != 200 || !strings.Contains(b, "rompe una prueba") || !strings.Contains(b, "revertido en @3") || !strings.Contains(b, "<strong>larga</strong>") || !strings.Contains(b, "--flag") {
		t.Fatalf("cambio @2: %d %s", w.Code, b[:min(len(b), 300)])
	}
	if !strings.Contains(body(e.get(t, "/equipo/jig/cambio/2/archivos")), `data-island="diff"`) {
		t.Fatal("falta la isla del diff")
	}

	w = e.get(t, "/equipo/jig/cambio/2/diff.json")
	if w.Code != 200 || !strings.Contains(body(w), `"path":"a.go"`) {
		t.Fatalf("diff.json: %d", w.Code)
	}
}

// Un diff grande no viaja entero: la lista trae los archivos sin texto como pendientes y la isla pide cada uno con ?archivo=.
func TestBigDiffLoadsFilesOnDemand(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/diff-rango/@1..@2"))
	if !strings.Contains(b, `"path":"big.go"`) || !strings.Contains(b, `"pending":true`) || strings.Contains(b, "grande") {
		t.Fatalf("lista: %s", b)
	}
	b = body(e.get(t, "/equipo/jig/diff-rango/@1..@2?archivo=big.go"))
	if !strings.Contains(b, "+grande") || strings.Contains(b, `"pending"`) {
		t.Fatalf("un archivo: %s", b)
	}
}

// Comparar no espera a que jig cuente un rango lento: sale enseguida y la cabecera vuelve a pedir las cifras.
func TestCompareDoesNotWaitForSlowStat(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/comparar/@0..@2"))
	if !strings.Contains(b, "Contando los archivos") || !strings.Contains(b, `hx-get="/equipo/jig/comparar/@0..@2?resumen=1"`) {
		t.Fatalf("sin esperar a jig: %s", b)
	}
	b = body(e.get(t, "/equipo/jig/comparar/@0..@2?resumen=1"))
	if !strings.Contains(b, "1 archivo<") || strings.Contains(b, "hx-get") || strings.Contains(b, "<html") {
		t.Fatalf("resumen: %s", b)
	}
}

// Tras arrancar, la lista de archivos de un proyecto grande ya está leída: la primera búsqueda no recorre el árbol.
func TestWarmSearchReadsBigTrees(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	projects, err := e.q.ListAllProjects(ctx)
	if err != nil || len(projects) == 0 {
		t.Fatal(err)
	}
	if err := codesearch.SetState(ctx, e.pl, projects[0].ID, codesearch.State{Tx: 3, Files: 5000}); err != nil {
		t.Fatal(err)
	}
	before := arboles.Load()
	e.srv.WarmSearch(ctx)
	if arboles.Load() == before {
		t.Fatal("no leyó el árbol al arrancar")
	}
	before = arboles.Load()
	b := body(e.get(t, "/equipo/jig/buscar?modo=texto&q=package"))
	// Queda como mucho la lectura de la raíz que hace la propia página; las carpetas ya no.
	if n := arboles.Load() - before; n > 1 {
		t.Fatalf("la búsqueda volvió a recorrer el árbol (%d llamadas): %s", n, b)
	}
}

func TestNotFoundAndTraversal(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for path, want := range map[string]int{
		"/equipo/jig/cambio/99":         404,
		"/equipo/jig/cambio/abc":        404,
		"/equipo/nada/":                 404,
		"/otra/jig/":                    404,
		"/equipo/jig/arbol/../../etc":   307, // el mux limpia la ruta y redirige
		"/equipo/jig/arbol/src/..%2fx":  404,
		"/equipo/jig/archivo/%2e%2e/x":  404,
		"/equipo/jig/arbol/no-existe":   404,
		"/equipo/jig/archivo/README.md": 200,
	} {
		if got := e.get(t, path).Code; got != want {
			t.Errorf("%s: %d, esperaba %d", path, got, want)
		}
	}
}

func TestWritesNeedSameOrigin(t *testing.T) {
	e := newEnv(t)
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/entrar/inicio", strings.NewReader("{}"))
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("un POST de otro origen debe dar 403, dio %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "http://localhost:8080/entrar/inicio", strings.NewReader("{}"))
	r.Header.Set("Origin", "http://localhost:8080")
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "publicKey") {
		t.Fatalf("un POST del mismo origen debe empezar la ceremonia: %d %s", w.Code, w.Body.String())
	}
}

func TestHealth(t *testing.T) {
	e := newEnv(t)
	w := e.get(t, "/salud")
	if w.Code != 200 || !strings.Contains(body(w), `"jigd":"ok"`) {
		t.Fatalf("salud: %d %s", w.Code, body(w))
	}
}
