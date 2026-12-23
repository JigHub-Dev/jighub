package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

// Las páginas de comunidad que recorren mucho hacen cola por dirección sin sesión, como la historia del código.
func TestPaginasCarasSinSesionHacenCola(t *testing.T) {
	e := newEnv(t)
	visit := authz.WithActor(tope.WithOrigin(context.Background(), "192.0.2.1"), authz.Anonymous) // la de httptest
	for range tope.VisitorReadsPerOrigin {
		release, ok := tope.VisitorRead(visit)
		if !ok {
			t.Fatal("sin turno antes del tope")
		}
		defer release()
	}
	for _, path := range []string{"/temas", "/agentes", "/para-empezar", "/orgs/equipo/resumen", "/equipo/jig/comunidad/gente",
		"/equipo/jig/comunidad/periodo", "/equipo/jig/comunidad/mantienen", "/equipo/tarjeta.png", "/u/ana/tarjeta.png"} {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "http://localhost:8080"+path, nil))
		cancel()
		if w.Body.Len() != 0 { // quien se fue mientras esperaba turno no recibe nada
			t.Errorf("%s: se atendió sin turno (%d)", path, w.Code)
		}
	}
}
