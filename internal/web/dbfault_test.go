package web_test

import (
	"net/http"
	"testing"
)

// Con la base sin conexiones, nada responde «no existe» ni «entra primero»: es un fallo nuestro y se dice (503).
func TestDBCaidaNoEs404(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	paths := []string{
		"/equipo/jig/issues", "/equipo/jig/issues/tablero", "/equipo/jig/issues/1", "/issues", "/ajustes",
		"/equipo/tableros", "/equipo/tableros/1", "/equipo/tableros/1/buscar?q=fallo",
		"/api/v1/projects/equipo/jig/issues",
	}
	if w := e.get(t, "/equipo/jig/issues"); w.Code != http.StatusOK {
		t.Fatalf("con la base en pie: %d", w.Code)
	}
	e.pool(t).Close() // ninguna consulta consigue conexión
	for _, p := range paths {
		if w := e.get(t, p); w.Code != http.StatusServiceUnavailable && w.Code != http.StatusInternalServerError {
			t.Errorf("%s: %d (%s), se esperaba 503 o 500", p, w.Code, w.Header().Get("Location"))
		}
	}
}
