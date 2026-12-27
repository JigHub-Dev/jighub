package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// filasConEstado: `.prop-fila` es una rejilla cuya primera columna es la del icono; sin él, el texto cae en ella y no se lee.
func filasConEstado(t *testing.T, html string) {
	t.Helper()
	filas := strings.Count(html, `class="prop-fila"`)
	conEstado := len(regexp.MustCompile(`class="prop-fila">\s*<div class="prop-estado">`).FindAllString(html, -1))
	if filas == 0 || conEstado != filas {
		t.Errorf("%d filas, %d con la columna del icono", filas, conEstado)
	}
}

// «No me toca» quita la revisión pedida y la saca de Inicio.
func TestNoMeToca(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t) // «ana»
	ana := mustUser(t, e, "ana")
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_name, note)
		SELECT id, 1, $1, 'user', $2, 'agent', 'bea', 'mira el borde' FROM projects`, ana.Handle, ana.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/?todas=1"), http.StatusOK, "mira el borde")
	var proj string
	if err := e.pool(t).QueryRow(context.Background(), `SELECT '/' || o.slug || '/' || p.slug FROM review_requests r JOIN projects p ON p.id = r.project_id JOIN organizations o ON o.id = p.org_id LIMIT 1`).Scan(&proj); err != nil {
		t.Fatal(err)
	}
	w := e.post(t, proj+"/por-revisar/quitarme", url.Values{"cambio": {"1"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("quitarme: %d %q", w.Code, w.Header().Get("Location"))
	}
	if b := body(e.get(t, "/?todas=1")); strings.Contains(b, "mira el borde") {
		t.Error("sigue pedida")
	}
}
