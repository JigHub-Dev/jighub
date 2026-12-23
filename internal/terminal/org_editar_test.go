package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenOrganizacionEditar(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.Path, string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"Equipo","description":"","website":""}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "organizacion", "editar", "o", "--nombre", "Equipo", "--enlaces", "Guía=https://e.example/g?a=1")
	if code != salidaBien || vista != "PATCH /api/v1/orgs/o/profile" || !strings.Contains(out, "Equipo") {
		t.Fatalf("editar: %d %q %s %s", code, vista, out, errs)
	}
	if want := `{"links":[{"label":"Guía","url":"https://e.example/g?a=1"}],"name":"Equipo"}`; cuerpo != want {
		t.Errorf("cuerpo: %s, quería %s", cuerpo, want)
	}
	vista = ""
	if code, _, _ := correr(dir, "organizacion", "editar", "o"); code != salidaUso || vista != "" {
		t.Errorf("sin nada que cambiar: %d %q", code, vista)
	}
}
