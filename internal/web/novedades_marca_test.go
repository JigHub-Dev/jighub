package web_test

import (
	"context"
	"strings"
	"testing"
)

// La marca de novedades sin leer sale a quien ya tenía cuenta, se quita al abrirlas y no vuelve.
func TestNovedadesSinLeer(t *testing.T) {
	e := newEnv(t)
	if b := expect(t, e.get(t, "/ayuda"), 200, "Novedades"); strings.Contains(b, "Novedades sin leer") {
		t.Error("sin cuenta no hay marca")
	}
	e.login(t)
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE users SET created_at = '2026-12-01' WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/ayuda"), 200, "Novedades sin leer", "cab-cuenta-punto")
	if b := expect(t, e.get(t, "/ayuda/novedades"), 200, "Versión de diciembre de 2026"); strings.Contains(b, "cab-cuenta-punto") {
		t.Error("al abrirlas la marca se quita en la misma página")
	}
	if b := expect(t, e.get(t, "/ayuda"), 200, "Novedades"); strings.Contains(b, "Novedades sin leer") {
		t.Error("la marca no vuelve")
	}
}
