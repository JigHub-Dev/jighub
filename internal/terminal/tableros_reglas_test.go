package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Una regla dice a qué opción pasa el campo, no solo qué campo toca.
func TestTableroVerDiceLaOpciónDeCadaRegla(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"number":1,"title":"Plan","visibility":"private","fields":[{"id":"c1","name":"Estado","kind":"select","options":[{"id":"o1","name":"Hecho"}]}],
			"views":[],"rules":[{"trigger":"closed","field":"c1","option":"o1"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "tablero", "ver", "eq", "1")
	if code != 0 || !strings.Contains(out, "Regla closed: Estado pasa a Hecho") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}
