package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDatosDeUnProyectoDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "ajeno"):
			// Sin los ajustes del proyecto, o de otro dueño.
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No puedes."}}`)
		case strings.HasSuffix(r.URL.Path, "/citation"):
			_, _ = io.WriteString(w, `{"text":"Proyecto, 2026","bibtex":"@software{p}"}`)
		case strings.HasSuffix(r.URL.Path, "/runs"):
			_, _ = io.WriteString(w, `{"data":[{"at":"2026-12-22T10:00:00Z","tip":7,"ok":true,"scope":"full","duration_ms":4200}]}`)
		default:
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"citar", "o/p"}, "GET /api/v1/projects/o/p/citation", "@software{p}"},
		{[]string{"verificacion", "corridas", "o/p"}, "GET /api/v1/projects/o/p/verification/runs", "@7  bien  full  4 s"},
		{[]string{"papelera", "o/p"}, "GET /api/v1/projects/o/p/trash", "vacía"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		if ultimo := pedido[len(pedido)-1]; ultimo != c.pide {
			t.Errorf("%v pidió %s", c.args, ultimo)
		}
		if !strings.Contains(out, c.quiero) {
			t.Errorf("%v: %q", c.args, out)
		}
	}
	if code, _, _ := correr(dir, "papelera", "ajeno/p"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
}
