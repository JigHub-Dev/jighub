package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPropuestaVerEnsenaLaRevisionYSeDescarta(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, r.Method+" "+r.URL.Path+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/verdicts"):
			_, _ = io.WriteString(w, `{"required":true,"approvals":0,"blocking":["beto"],"missing":"Hay cambios pedidos por @beto.","verdicts":[{"id":"abc","reviewer":{"handle":"beto"},"version":2,"verdict":"request_changes","counts":true}]}`)
		default:
			_, _ = io.WriteString(w, `{"number":3,"title":"Una guía","state":"open","version":2,"author":"ana"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "propuesta", "ver", "o/p", "3")
	for _, quiero := range []string{"cambios pedidos por @beto", "pide cambios", "veredicto abc", "propuesta comentarios o/p 3"} {
		if code != 0 || !strings.Contains(out, quiero) {
			t.Fatalf("falta %q: %d %s %s", quiero, code, out, errs)
		}
	}
	if code, out, errs = correr(dir, "propuesta", "ver", "o/p", "3", "--json"); code != 0 || !strings.Contains(out, `"review"`) || !strings.Contains(out, `"title"`) {
		t.Fatalf("con --json va en un solo objeto: %d %s %s", code, out, errs)
	}
	if code, _, errs = correr(dir, "cambio", "comentarios", "o/p", "propuesta:3"); code == 0 || !strings.Contains(errs, "propuesta comentarios o/p 3") {
		t.Fatalf("una propuesta pedida como cambio dice su orden: %d %s", code, errs)
	}
	pedido = nil
	if code, _, _ = correr(dir, "propuesta", "revisar", "o/p", "3", "--descartar", "abc"); code == 0 || len(pedido) != 0 {
		t.Fatalf("sin motivo no se pide nada: %v", pedido)
	}
	if code, _, errs = correr(dir, "propuesta", "revisar", "o/p", "3", "--descartar", "abc", "--motivo", "ya está"); code != 0 {
		t.Fatalf("descartar: %d %s", code, errs)
	}
	if got := strings.Join(pedido, "\n"); !strings.Contains(got, "POST /api/v1/projects/o/p/proposals/3/verdicts/abc/dismiss") || !strings.Contains(got, `"reason":"ya está"`) {
		t.Fatalf("lo pedido: %s", got)
	}
}
