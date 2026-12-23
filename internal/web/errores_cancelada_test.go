package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Una petición que cancela quien pedía no es un fallo del servidor: ni 502 ni 503.
func TestPeticionCanceladaNoEsFallo(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest(http.MethodGet, "/x", nil).WithContext(ctx)
	s := &Server{}
	for name, answer := range map[string]func(w http.ResponseWriter){
		"jigd":   func(w http.ResponseWriter) { s.jigdFail(w, r, context.Canceled) },
		"página": func(w http.ResponseWriter) { s.fail(w, r, http.StatusServiceUnavailable, "No se pudo", "") },
	} {
		w := httptest.NewRecorder()
		answer(w)
		if w.Code != statusClientGone {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}
