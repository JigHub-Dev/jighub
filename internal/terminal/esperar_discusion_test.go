package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «jh esperar discusion» sale bien con respuesta aceptada y mal si la pregunta se cierra sin ella.
func TestEsperarDiscusion(t *testing.T) {
	respuesta := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, respuesta)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	respuesta = `{"number":3,"title":"¿Cómo?","state":"abierta","answered":true,"answer_comment_id":"ab-1","thread":[{"id":"ab-1","body":"Con el instalador."}]}`
	code, out, errs := correr(dir, "esperar", "discusion", "o/p", "3")
	if code != salidaBien || !strings.Contains(out, "Con el instalador.") {
		t.Fatalf("respondida: %d %q %s", code, out, errs)
	}
	respuesta = `{"number":3,"title":"¿Cómo?","state":"cerrada","answered":false}`
	if code, _, _ = correr(dir, "esperar", "discusion", "o/p", "3"); code != salidaRechazo {
		t.Fatalf("cerrada sin respuesta: %d", code)
	}
}
