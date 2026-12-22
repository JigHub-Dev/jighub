package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

// El crudo aparta memoria del presupuesto: sin sitio contesta 503 con Retry-After en vez de leer el archivo.
func TestCrudoSinMemoriaContesta503(t *testing.T) {
	e := newCodeEnv(t)
	other := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	_, release, err := tope.Heavy.TryReserve(other, tope.Heavy.Max())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w := e.get(t, "/equipo/jig/crudo/@3/a.go")
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("sin memoria: %d %q", w.Code, w.Header().Get("Retry-After"))
	}
	release()
	if w := e.get(t, "/equipo/jig/crudo/@3/a.go"); w.Code != http.StatusOK {
		t.Fatalf("con memoria: %d", w.Code)
	}
}

func TestCrudoNoAtiendeVariosTramos(t *testing.T) {
	e := newCodeEnv(t)
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/crudo/@3/a.go", nil)
	r.Header.Set("Range", "bytes=0-0,2-2")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || body(w) != "package a\n\nfunc A() { x() }\nfunc B() {}\n" {
		t.Fatalf("varios tramos: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
}
