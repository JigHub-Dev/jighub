package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLasListasDicenCualesSeUnenSolas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"org":"o","project":"p","number":3,"title":"Una guía","author":"beto","auto_merge_pending":true},`+
			`{"org":"o","project":"p","number":4,"title":"Otra","author":"beto"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "pendientes")
	if code != 0 || strings.Count(out, "se une sola cuando pase") != 1 {
		t.Fatalf("pendientes: %d %s %s", code, out, errs)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "o/p #4") && strings.Contains(l, "se une sola") {
			t.Fatalf("marca la que no espera: %s", l)
		}
	}
}
