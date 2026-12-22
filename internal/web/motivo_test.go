package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestMotivoDeUnaLineaDelCambio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.blame = []any{
		map[string]any{"from": 1, "to": 2, "tx": 1, "agent": "bea", "motive": "primera versión", "time_unix_ms": 1797860000000},
		map[string]any{"from": 3, "to": 3, "tx": nil, "agent": "", "motive": "", "time_unix_ms": 0},
	}
	lastJigd.mu.Unlock()

	if page := body(e.get(t, "/equipo/jig/cambio/2/archivos")); !strings.Contains(page, `data-why="/equipo/jig/cambio/2/motivo.json?archivo={path}&amp;linea={line}&amp;lado={side}"`) {
		t.Fatalf("la isla no lleva data-why: %.600s", page)
	}

	type motivo struct {
		Tx                  uint64
		Agent, Motive, Href string
		At                  int64
	}
	read := func(t *testing.T, query string) motivo {
		t.Helper()
		var m motivo
		b := expect(t, e.get(t, "/equipo/jig/cambio/2/motivo.json?"+query), http.StatusOK)
		if err := json.Unmarshal([]byte(b), &m); err != nil {
			t.Fatalf("%s: %v %s", query, err, b)
		}
		return m
	}

	// Una línea añadida es de este @N.
	if m := read(t, "archivo=a.go&linea=1&lado=nuevo"); m.Tx != 2 || m.Agent != "ana" || m.Motive != "rompe una prueba" || m.Href != "/equipo/jig/cambio/2" || m.At == 0 {
		t.Errorf("lado nuevo: %+v", m)
	}
	// Una de antes, del cambio que la escribió según `blame` en el padre.
	if m := read(t, "archivo=a.go&linea=2&lado=viejo"); m.Tx != 1 || m.Agent != "bea" || m.Motive != "primera versión" || m.Href != "/equipo/jig/cambio/1" {
		t.Errorf("lado viejo: %+v", m)
	}
	// Sin origen conocido se atribuye al padre.
	if m := read(t, "archivo=a.go&linea=3&lado=viejo"); m.Tx != 1 || m.Agent != "" {
		t.Errorf("origen desconocido: %+v", m)
	}

	for query, code := range map[string]int{
		"archivo=a.go&linea=9&lado=viejo":     http.StatusNotFound,
		"archivo=../x&linea=1&lado=viejo":     http.StatusBadRequest,
		"archivo=a.go&linea=0&lado=viejo":     http.StatusBadRequest,
		"archivo=a.go&linea=1&lado=cualquier": http.StatusBadRequest,
		"linea=1&lado=nuevo":                  http.StatusBadRequest,
	} {
		expect(t, e.get(t, "/equipo/jig/cambio/2/motivo.json?"+query), code)
	}
	// El primer cambio no tiene líneas anteriores (y @0 sería la punta).
	expect(t, e.get(t, "/equipo/jig/cambio/1/motivo.json?archivo=a.go&linea=1&lado=viejo"), http.StatusNotFound)
	expect(t, e.get(t, "/equipo/jig/cambio/99/motivo.json?archivo=a.go&linea=1&lado=nuevo"), http.StatusNotFound)

	// Mismo permiso que la vista de archivo: lo privado no se lee sin sesión.
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	expect(t, e.get(t, "/equipo/jig/cambio/2/motivo.json?archivo=a.go&linea=1&lado=viejo"), http.StatusNotFound)
}

// En la comparación de dos puntos las añadidas se preguntan en @B y las demás en @A; en la propuesta las añadidas son de la
// propuesta (aún sin @N) y las demás, de su base.
func TestMotivoEnCompararYEnPropuestas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.blame = []any{
		map[string]any{"from": 1, "to": 2, "tx": 1, "agent": "bea", "motive": "primera versión", "time_unix_ms": 1797860000000},
		map[string]any{"from": 3, "to": 3, "tx": nil, "agent": "", "motive": "", "time_unix_ms": 0},
	}
	lastJigd.files = map[string]string{"a.go": "uno\ndos\ntres\n"}
	lastJigd.mu.Unlock()

	read := func(t *testing.T, ruta string) (m struct {
		Tx                  uint64
		Propuesta           int
		Agent, Motive, Href string
	}) {
		t.Helper()
		b := expect(t, e.get(t, ruta), http.StatusOK)
		if err := json.Unmarshal([]byte(b), &m); err != nil {
			t.Fatalf("%s: %v %s", ruta, err, b)
		}
		return m
	}

	const rango = "/equipo/jig/diff-rango/@1..@2"
	if page := body(e.get(t, "/equipo/jig/comparar/@1..@2")); !strings.Contains(page, `data-why="`+rango+`/motivo.json?archivo={path}&amp;linea={line}&amp;lado={side}&amp;cada=linea"`) {
		t.Fatalf("la comparación no lleva data-why: %.600s", page)
	}
	if m := read(t, rango+"/motivo.json?archivo=a.go&linea=2&lado=nuevo"); m.Tx != 1 || m.Agent != "bea" || m.Href != "/equipo/jig/cambio/1" {
		t.Errorf("comparar, lado nuevo: %+v", m)
	}
	if m := read(t, rango+"/motivo.json?archivo=a.go&linea=3&lado=viejo"); m.Tx != 1 || m.Agent != "" {
		t.Errorf("comparar, origen desconocido: %+v", m)
	}
	for ruta, code := range map[string]int{
		"/equipo/jig/diff-rango/@0..@2/motivo.json?archivo=a.go&linea=1&lado=viejo": http.StatusNotFound,
		"/equipo/jig/diff-rango/@2..@2/motivo.json?archivo=a.go&linea=1&lado=nuevo": http.StatusNotFound,
		"/equipo/jig/diff-rango/@1..@9/motivo.json?archivo=a.go&linea=1&lado=nuevo": http.StatusNotFound,
		"/equipo/jig/diff-rango/@2..@1/motivo.json?archivo=a.go&linea=1&lado=nuevo": http.StatusBadRequest,
		rango + "/motivo.json?archivo=a.go&linea=0&lado=nuevo":                      http.StatusBadRequest,
	} {
		expect(t, e.get(t, ruta), code)
	}

	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Cambia a"}, "modo": {"archivo"}, "base": {baseDelFormulario(t, e)}, "ruta": {"a.go", "", ""}, "contenido": {"uno\nDOS\ntres\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %.300s", w.Code, w.Body.String())
	}
	const motivo = "/equipo/jig/propuestas/1/motivo.json"
	if page := body(e.get(t, "/equipo/jig/propuestas/1/archivos")); !strings.Contains(page, `data-why="`+motivo+`?v=1&amp;archivo={path}&amp;linea={line}&amp;lado={side}"`) {
		t.Fatalf("la propuesta no lleva data-why: %.600s", page)
	}
	if m := read(t, motivo+"?v=1&archivo=a.go&linea=2&lado=nuevo"); m.Propuesta != 1 || m.Tx != 0 || m.Agent != "ana" || m.Motive != "Cambia a" || m.Href != "/equipo/jig/propuestas/1" {
		t.Errorf("propuesta, lado nuevo: %+v", m)
	}
	if m := read(t, motivo+"?v=1&archivo=a.go&linea=2&lado=viejo"); m.Tx != 1 || m.Agent != "bea" {
		t.Errorf("propuesta, lado viejo: %+v", m)
	}
	// Otra versión que la actual, o un archivo que la propuesta no toca: nada.
	expect(t, e.get(t, motivo+"?v=2&archivo=a.go&linea=1&lado=viejo"), http.StatusNotFound)
	expect(t, e.get(t, motivo+"?archivo=a.go&linea=1&lado=nuevo"), http.StatusNotFound)
	expect(t, e.get(t, motivo+"?v=1&archivo=b.go&linea=1&lado=viejo"), http.StatusNotFound)

	// El mismo permiso que el diff: lo privado no se lee sin sesión.
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	expect(t, e.get(t, motivo+"?v=1&archivo=a.go&linea=1&lado=nuevo"), http.StatusNotFound)
	expect(t, e.get(t, rango+"/motivo.json?archivo=a.go&linea=1&lado=nuevo"), http.StatusNotFound)
}

// baseDelFormulario es el @N que manda el formulario de «Nueva propuesta»: sin él no se cambia un archivo que ya existe.
func baseDelFormulario(t *testing.T, e *env) string {
	t.Helper()
	return campo(t, expect(t, e.get(t, "/equipo/jig/propuestas/nueva"), http.StatusOK), "base")
}

// Si el archivo de la base ya no es el que se comparó, las líneas viejas no dicen nada: antes eso que un autor equivocado.
func TestMotivoDeUnaPropuestaConOtraBaseNoDiceNada(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.blame = []any{map[string]any{"from": 1, "to": 3, "tx": 1, "agent": "bea", "motive": "m", "time_unix_ms": 0}}
	lastJigd.files = map[string]string{"a.go": "uno\ndos\n"}
	lastJigd.mu.Unlock()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Cambia a"}, "modo": {"archivo"}, "base": {baseDelFormulario(t, e)}, "ruta": {"a.go", "", ""}, "contenido": {"uno\nDOS\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %.300s", w.Code, w.Body.String())
	}
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{"a.go": "otra\ncosa\n"}
	lastJigd.mu.Unlock()
	expect(t, e.get(t, "/equipo/jig/propuestas/1/motivo.json?v=1&archivo=a.go&linea=1&lado=viejo"), http.StatusNotFound)
}
