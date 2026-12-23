package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «discusion ver» dice qué comentarios van dentro de un hilo y cómo se contesta y se marca la respuesta; una bloqueada, no.
func TestDiscusionVerDiceComoContestar(t *testing.T) {
	bloqueada := "false"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"number":3,"answered":false,"locked":`+bloqueada+`,"thread":[{"id":"ab-1","body":"uno"},{"id":"ab-2","body":"dos","reply":true}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	_, salida, errs := correr(dir, "discusion", "ver", "o/p", "3")
	for _, quiero := range []string{"↳ en un hilo  id ab-2", "discusion responder o/p 3", "discusion respuesta"} {
		if !strings.Contains(salida, quiero) {
			t.Errorf("falta %q en %q (%s)", quiero, salida, errs)
		}
	}
	bloqueada = "true"
	if _, salida, _ := correr(dir, "discusion", "ver", "o/p", "3"); strings.Contains(salida, "Para responder") {
		t.Errorf("una bloqueada no admite respuestas: %q", salida)
	}
}
