package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «issue clasificar --vence» manda due_on, también vacío para quitarla, y enseña si está vencido.
func TestIssueClasificarVence(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		_, _ = io.WriteString(w, `{"number":7,"due_on":"2000-01-02","overdue":true}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "issue", "clasificar", "o/p", "7", "--vence", "2000-01-02")
	if code != salidaBien || visto != `PATCH /api/v1/projects/o/p/issues/7 {"due_on":"2000-01-02"}` {
		t.Fatalf("%d %q %s", code, visto, errs)
	}
	if !strings.Contains(out, "Fecha límite: 2000-01-02 (vencido)") {
		t.Errorf("salida: %q", out)
	}
	if code, _, errs := correr(dir, "issue", "clasificar", "o/p", "7", "--vence", ""); code != salidaBien || visto != `PATCH /api/v1/projects/o/p/issues/7 {"due_on":""}` {
		t.Fatalf("quitar: %d %q %s", code, visto, errs)
	}
}
