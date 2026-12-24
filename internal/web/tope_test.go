package web_test

import (
	"context"
	"html"
	"strings"
	"testing"
)

// Sin ninguna tarjeta (proyecto sin issues, o un filtro sin coincidencias) la isla recibe una lista vacía, no null.
func TestTableroDeIssuesVacio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, path := range []string{"/equipo/jig/issues/tablero", "/equipo/jig/issues/tablero?q=nada-con-esto"} {
		if b := html.UnescapeString(body(e.get(t, path))); !strings.Contains(b, `"tarjetas":[]`) {
			t.Errorf("%s: falta \"tarjetas\":[]", path)
		}
	}
}

// Con muchos issues el tablero pinta un tope por columna, dice cuántos faltan y deja verlos.
func TestTableroDeIssuesConTope(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO issues (project_id, number, title, author_kind, author_name)
		SELECT p.id, g, 'Issue ' || g, 'user', 'ana' FROM projects p, generate_series(1, 130) g WHERE p.slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	b := html.UnescapeString(body(e.get(t, "/equipo/jig/issues/tablero")))
	for _, want := range []string{`"resto":30`, `tablero?tope=200"`, `"todas":"/equipo/jig/issues?q=`} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %s", want)
		}
	}
	if b := html.UnescapeString(body(e.get(t, "/equipo/jig/issues/tablero?tope=200"))); strings.Contains(b, `"resto"`) || !strings.Contains(b, `"#1"`) {
		t.Error("con tope=200 caben los 130")
	}
}
