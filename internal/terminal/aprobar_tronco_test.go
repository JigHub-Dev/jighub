package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Un cambio retenido en otro tronco se mira y se decide nombrándolo.
func TestAprobarEnOtroTronco(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"data":[],"next_cursor":null}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{
		{"aprobaciones", "o/p", "--tronco", "v1"},
		{"aprobar", "o/p", "A3", "--tronco", "v1"},
		{"rechazar", "o/p", "A4", "--tronco", "v1", "--motivo", "no"},
		{"aprobar", "o/p", "A5"},
	} {
		if code, _, errs := correr(dir, args...); code != salidaBien {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	want := "GET /api/v1/projects/o/p/approvals?state=pending&trunk=v1 ; POST /api/v1/projects/o/p/approvals/A3/approve?trunk=v1 ; " +
		"POST /api/v1/projects/o/p/approvals/A4/reject?trunk=v1 ; POST /api/v1/projects/o/p/approvals/A5/approve"
	if got := strings.Join(vistas, " ; "); got != want {
		t.Errorf("pidió %q", got)
	}
}
