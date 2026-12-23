package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRespuestasDeOrganizacion(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visto = r.Method + " " + r.URL.Path
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, _, errores := correr(dir, "respuestas", "--organizacion", "acme"); code != salidaBien || visto != "GET /api/v1/orgs/acme/reply-templates" {
		t.Fatalf("listar: %d %q %s", code, visto, errores)
	}
	if code, _, errores := correr(dir, "respuesta", "borrar", "x1", "--organizacion", "acme"); code != salidaBien || visto != "DELETE /api/v1/orgs/acme/reply-templates/x1" {
		t.Fatalf("borrar: %d %q %s", code, visto, errores)
	}
	if code, _, _ := correr(dir, "respuestas", "--organizacion", "acme", "--proyecto", "acme/web"); code != salidaUso {
		t.Errorf("con las dos: %d", code)
	}
}
