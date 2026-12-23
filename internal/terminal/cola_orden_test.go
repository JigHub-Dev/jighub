package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «cola ordenar» manda los números en su orden o el plan; sin ninguno o con los dos no pide nada.
func TestColaOrdenar(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"done":[12,7],"not_queued":[30]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "cola", "ordenar", "o/p", "#12, 7,30", "--prioridad", "alta")
	if code != salidaBien || !strings.Contains(out, "en este orden: #12 #7") || !strings.Contains(out, "No están en la cola: #30") {
		t.Fatalf("ordenar: %d %q %s", code, out, errs)
	}
	if code, _, errs := correr(dir, "cola", "ordenar", "o/p", "--plan", "5"); code != salidaBien {
		t.Fatalf("plan: %d %s", code, errs)
	}
	for _, mal := range [][]string{{"cola", "ordenar", "o/p"}, {"cola", "ordenar", "o/p", "1", "--plan", "5"}, {"cola", "ordenar", "o/p", "uno"}} {
		if code, _, _ := correr(dir, mal...); code != salidaUso {
			t.Errorf("%v: %d", mal, code)
		}
	}
	quiero := []string{
		`POST /api/v1/projects/o/p/queue/order {"numbers":[12,7,30],"priority":"alta"}`,
		`POST /api/v1/projects/o/p/queue/order {"plan":5}`,
	}
	if strings.Join(vistas, "\n") != strings.Join(quiero, "\n") {
		t.Errorf("peticiones: %q", vistas)
	}
}
