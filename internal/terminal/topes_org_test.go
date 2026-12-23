package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Sin opciones lee los topes de la organización; con ellas manda solo lo dado.
func TestOrganizacionTopes(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		_, _ = io.WriteString(w, `{"issues":10,"proposals":0,"discussions":0}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, salida, _ := correr(dir, "organizacion", "topes", "o")
	if code != salidaBien || visto != "GET /api/v1/orgs/o/moderation/open-caps " || !strings.Contains(salida, "Issues: hasta 10 a la vez.") {
		t.Fatalf("leer: %d %q %q", code, visto, salida)
	}
	if code, _, _ := correr(dir, "organizacion", "topes", "o", "--discusiones", "0"); code != salidaBien ||
		visto != `PATCH /api/v1/orgs/o/moderation/open-caps {"discussions":0}` {
		t.Fatalf("poner: %d %q", code, visto)
	}
}
