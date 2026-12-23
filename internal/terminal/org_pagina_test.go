package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenOrganizacionPagina(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"slug":"o","name":"Equipo","description":"Hacemos jig.","projects":2,"links":[{"label":"Guía","url":"https://e.example/g"}],"people":[{"handle":"ana","display_name":"Ana","kind":"person","role":"owner"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "organizacion", "pagina", "o")
	if code != salidaBien || vista != "GET /api/v1/orgs/o/profile" {
		t.Fatalf("organizacion pagina: %d %q %s %s", code, vista, out, errs)
	}
	for _, want := range []string{"Equipo", "Hacemos jig.", "Enlace Guía: https://e.example/g", "@ana"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	vista = ""
	if code, _, _ := correr(dir, "organizacion", "pagina", ".."); code != salidaUso || vista != "" {
		t.Errorf("organización rara: %d %q", code, vista)
	}
}
