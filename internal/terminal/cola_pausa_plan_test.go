package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «cola pausar --plan» y «cola reanudar --plan» mandan el número del issue; uno que no lo es no llega a pedirse.
func TestColaPausarUnPlan(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, out, errs := correr(dir, "cola", "pausar", "o/p", "--plan", "#12", "--motivo", "cambia"); code != salidaBien || !strings.Contains(out, "Plan #12 en pausa") {
		t.Fatalf("pausar: %d %q %s", code, out, errs)
	}
	if code, out, errs := correr(dir, "cola", "reanudar", "o/p", "--plan", "12"); code != salidaBien || !strings.Contains(out, "plan #12 vuelve") {
		t.Fatalf("reanudar: %d %q %s", code, out, errs)
	}
	if code, _, _ := correr(dir, "cola", "pausar", "o/p", "--plan", "doce"); code != salidaUso {
		t.Fatalf("un plan que no es un número: %d", code)
	}
	for _, quiero := range []string{
		`POST /api/v1/projects/o/p/queue/pause {"plan":12,"reason":"cambia"}`,
		`DELETE /api/v1/projects/o/p/queue/pause?plan=12 `,
	} {
		if !strings.Contains(strings.Join(vistas, "\n"), quiero) {
			t.Errorf("no se pidió %s en %q", quiero, vistas)
		}
	}
	if len(vistas) != 2 {
		t.Errorf("peticiones: %q", vistas)
	}
}
