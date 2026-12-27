package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Lo que llega en 0-RTT se puede repetir: solo pasa lo que repetido no hace nada.
func TestEarlyDataOnlyServesReplayableReads(t *testing.T) {
	h := earlyData(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	for _, c := range []struct {
		method, path, header, value string
		early                       bool
		want                        int
	}{
		{"GET", "/", "", "", true, 200},
		{"HEAD", "/static/app-AAAAAAAA.js", "", "", true, 200},
		{"GET", "/explorar", "", "", true, 200},
		{"GET", "/", "Cookie", "jighub_sesion=x", true, 425},
		{"GET", "/static/app-AAAAAAAA.js", "Authorization", "Bearer x", true, 425},
		{"GET", "/?t=x", "", "", true, 425},
		{"POST", "/", "", "", true, 425},
		{"GET", "/invitacion/x", "", "", true, 425},
		{"POST", "/salir", "Cookie", "jighub_sesion=x", false, 200}, // sin 0-RTT no cambia nada
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		if c.header != "" {
			r.Header.Set(c.header, c.value)
		}
		if c.early {
			r.Header.Set("Early-Data", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s %s %s early=%v: %d, se esperaba %d", c.method, c.path, c.header, c.early, w.Code, c.want)
		}
	}
}
