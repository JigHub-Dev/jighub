package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «fuera ver» lista la cola; «fuera cerrar» manda los números y el motivo, y dice lo que no se pudo.
func TestFueraVerYCerrar(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"issues":[{"number":4,"title":"ruido","author":"beto","agent":false,"created_at":"2026-12-22T00:00:00Z"}],"discussions":[],"proposals":[],"more":false}`)
			return
		}
		_, _ = io.WriteString(w, `{"closed":{"issues":[4],"discussions":[],"proposals":[]},"failed":[{"kind":"discussion","number":2,"message":"Es de quien modera."}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, salida, errores := correr(dir, "fuera", "ver", "o/p")
	if code != salidaBien || visto != "GET /api/v1/projects/o/p/outside " || !strings.Contains(salida, "#4 ruido") {
		t.Fatalf("ver: %d %q %q %q", code, visto, salida, errores)
	}
	code, salida, errores = correr(dir, "fuera", "cerrar", "o/p", "--issues", "#4", "--discusiones", "2")
	if code != salidaOtro || visto != `POST /api/v1/projects/o/p/outside/close {"discussions":[2],"issues":[4],"reason":"not_planned"}` ||
		!strings.Contains(salida, "Sin cerrar, la discusión #2") {
		t.Fatalf("cerrar: %d %q %q %q", code, visto, salida, errores)
	}
	if code, _, _ := correr(dir, "fuera", "cerrar", "o/p"); code != salidaUso {
		t.Fatalf("sin números: %d", code)
	}
}
