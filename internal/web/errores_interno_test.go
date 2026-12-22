package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/obs"
)

// Un pánico da una página propia con qué hacer y el identificador del fallo, sin el detalle técnico para quien no administra.
func TestPanicoDaPaginaConIdentificador(t *testing.T) {
	s := &Server{}
	h := obs.WithRequestIDMiddleware(s.recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("secreto interno") })))
	r := httptest.NewRequest(http.MethodGet, "/proyectos", nil)
	r.Header.Set(obs.RequestIDHeader, "prueba-panico-1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	b := w.Body.String()
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("código %d", w.Code)
	}
	for _, want := range []string{"Algo se rompió de nuestro lado", "avisa a quien administra", "prueba-panico-1", `href="/"`} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	for _, no := range []string{"secreto interno", "La pila está"} {
		if strings.Contains(b, no) {
			t.Errorf("sobra %q", no)
		}
	}
}
