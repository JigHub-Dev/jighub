package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCambioVerFicha(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":7,"kind":"land","agent":"claude-ana","agent_says":{"motive":"arregla el login"},"server_saw":{"reverted_by":9,"verified":{"green_tx":8}},"changed_files":[{"op":"modify","path":"main.go"}],"links":{"in":[{"kind":"reverts","tx":9}],"out":[]}}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "cambio", "ver", "o/p", "@7")
	if code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiere := range []string{"claude-ana", "arregla el login", "Revertido por @9", "revertir o/p @9", "Verificado", "Lo enlaza (reverts) @9", "main.go"} {
		if !strings.Contains(out, quiere) {
			t.Fatalf("falta %q en %q", quiere, out)
		}
	}
}
