package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Las órdenes que cubren rutas que no tenían: cada una pide lo suyo y los ajustes solo cambian lo que se dice.
func TestOrdenesDeParidad(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/analysis/settings"):
			_, _ = w.Write([]byte(`{"gate_severity":"high","gate_coverage":80,"notify":true,"gate_all":false}`))
		case strings.HasSuffix(r.URL.Path, "/analysis/follow"):
			_, _ = w.Write([]byte(`{"follow":true}`))
		case strings.HasSuffix(r.URL.Path, "/subscription"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/issue-exports"):
			_, _ = w.Write([]byte(`{"data":[{"id":"e1","state":"ready","issues":3}]}`))
		case strings.HasSuffix(r.URL.Path, "/issue-imports"):
			_, _ = w.Write([]byte(`{"data":[{"id":"i1","state":"done","issues":2}]}`))
		case strings.Contains(r.URL.Path, "/issue-images/"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNG!"))
		case strings.HasSuffix(r.URL.Path, "/membership"):
			_, _ = w.Write([]byte(`{"org":"o","listed":false}`))
		default:
			_, _ = w.Write([]byte(`{"name":"lib","keep_versions":0}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	foto := filepath.Join(t.TempDir(), "foto.png")
	const base = "/api/v1/projects/o/p"
	for _, c := range []struct {
		orden []string
		pide  []string
		sale  string
	}{
		{[]string{"analisis", "ajustes", "o/p"}, []string{"GET " + base + "/analysis/settings", "GET " + base + "/analysis/follow"}, "Sigues sus avisos."},
		{[]string{"analisis", "ajustes", "o/p", "--cobertura", "90", "--todo-lo-abierto", "si"},
			[]string{"GET " + base + "/analysis/settings", "PUT " + base + `/analysis/settings {"gate_severity":"high","gate_coverage":90,"notify":true,"gate_all":true}`}, "Impide entrar"},
		{[]string{"propuesta", "dejar", "o/p", "4"}, []string{"DELETE " + base + "/proposals/4/subscription"}, "Ya no la sigues"},
		{[]string{"discusion", "dejar", "o/p", "5"}, []string{"DELETE " + base + "/discussions/5/subscription"}, "Ya no la sigues"},
		{[]string{"issue", "exportaciones", "o/p"}, []string{"GET " + base + "/issue-exports"}, "e1"},
		{[]string{"issue", "importaciones", "o/p"}, []string{"GET " + base + "/issue-imports"}, "i1"},
		{[]string{"issue", "imagen-bajar", "o/p", "abc-1", "--en", foto}, []string{"GET " + base + "/issue-images/abc-1"}, "foto.png"},
		{[]string{"organizacion", "pertenencia", "o"}, []string{"GET /api/v1/orgs/o/membership"}, "No sales"},
		{[]string{"paquete", "conservar-todas", "o/p", "npm", "lib"}, []string{"PATCH " + base + `/packages/npm/lib {"keep_versions":0}`}, "conserva todas"},
	} {
		vistas = nil
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || !slices.Equal(vistas, c.pide) || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vistas, out, errs)
		}
	}
	if datos, err := os.ReadFile(foto); err != nil || string(datos) != "PNG!" {
		t.Errorf("imagen: %q %v", datos, err)
	}
	vistas = nil
	for _, mal := range [][]string{
		{"analisis", "ajustes", "o/p", "--gravedad", "enorme"},
		{"analisis", "ajustes", "o/p", "--cobertura", "101"},
		{"analisis", "ajustes", "o/p", "--notificar", "quiza"},
		{"issue", "imagen-bajar", "o/p", "abc-1", "--en", foto},
		{"issue", "imagen-bajar", "o/p", "abc-1"},
	} {
		if code, _, _ := correr(dir, mal...); code != salidaUso || len(vistas) != 0 {
			t.Errorf("%v: %d %q", mal, code, vistas)
		}
	}
}
