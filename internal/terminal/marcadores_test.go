package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMarcadores(t *testing.T) {
	var pide, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pide, cuerpo = r.Method+" "+r.URL.RequestURI(), string(b)
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"data":[{"name":"produccion","kind":"moving","tx":4,"reason":"sube","protected":true}],"next_cursor":null}`)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = io.WriteString(w, `{"name":"estable","kind":"moving","tx":5}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "marcadores", "o/p", "--tronco", "v1")
	if code != 0 || !strings.Contains(out, "@produccion") || !strings.Contains(out, "móvil") || !strings.Contains(out, "protegido") || pide != "GET /api/v1/projects/o/p/markers?trunk=v1" {
		t.Fatalf("lista: %d %q %q %q", code, out, errs, pide)
	}
	code, out, errs = correr(dir, "marcador", "crear", "o/p", "@estable", "--cambio", "@5", "--motivo", "la buena", "--movil")
	if code != 0 || !strings.Contains(out, "@estable") || pide != "POST /api/v1/projects/o/p/markers" || !strings.Contains(cuerpo, `"kind":"moving"`) || !strings.Contains(cuerpo, `"tx":5`) || !strings.Contains(cuerpo, `"name":"estable"`) {
		t.Fatalf("crear: %d %q %q %q %q", code, out, errs, pide, cuerpo)
	}
	if code, _, errs := correr(dir, "marcador", "mover", "o/p", "estable", "--cambio", "6", "--motivo", "avanza"); code != 0 || pide != "POST /api/v1/projects/o/p/markers/estable/move" {
		t.Fatalf("mover: %d %q %q", code, errs, pide)
	}
	if code, _, errs := correr(dir, "marcador", "borrar", "o/p", "estable", "--motivo", "ya no"); code != 0 || pide != "DELETE /api/v1/projects/o/p/markers/estable?reason=ya+no" {
		t.Fatalf("borrar: %d %q %q", code, errs, pide)
	}
	pide = ""
	for _, args := range [][]string{
		{"marcador", "crear", "o/p", "v2", "--motivo", "sin cambio"},
		{"marcador", "crear", "o/p", "v2", "--cambio", "3"},
		{"marcador", "borrar", "o/p", "v2"},
	} {
		if code, _, _ := correr(dir, args...); code != salidaUso || pide != "" {
			t.Fatalf("%v: %d %q", args, code, pide)
		}
	}
}
