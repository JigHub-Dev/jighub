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

func TestPorRevisarEnLaWeb(t *testing.T) {
	e := newVivoEnv(t)
	if w := e.get(t, "/por-revisar"); w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
		t.Fatalf("sin sesión: %d", w.Code)
	}
	e.login(t) // «ana»
	if w := e.get(t, "/por-revisar"); w.Code != http.StatusOK || !strings.Contains(body(w), "No te toca revisar nada") {
		t.Fatalf("vacía: %d", w.Code)
	}
	ana := mustUser(t, e, "ana")
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_name, note)
		SELECT id, 1, $1, 'user', $2, 'agent', 'bea', 'mira el borde' FROM projects`, ana.Handle, ana.ID); err != nil {
		t.Fatal(err)
	}
	b := body(e.get(t, "/por-revisar"))
	for _, want := range []string{"Cambio @1", "Te pidieron revisar el cambio", "mira el borde", `/por-revisar?ver=cambio`} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	if b := body(e.get(t, "/por-revisar?ver=pedida")); strings.Contains(b, "Cambio @1") {
		t.Error("el filtro no filtra")
	}
	filasConEstado(t, b)
	var proj string
	if err := e.pool(t).QueryRow(context.Background(), `SELECT '/' || o.slug || '/' || p.slug FROM review_requests r JOIN projects p ON p.id = r.project_id JOIN organizations o ON o.id = p.org_id LIMIT 1`).Scan(&proj); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, proj+"/por-revisar/quitarme", url.Values{"cambio": {"1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("quitarme: %d", w.Code)
	}
	if b := body(e.get(t, "/por-revisar")); strings.Contains(b, "Cambio @1") {
		t.Error("sigue pedida")
	}
}
