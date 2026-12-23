package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «cola pausar», «cola reanudar», «cola agotadas» y «cola devolver» van a sus rutas; lo que escribió otro sale sin órdenes
// para la terminal, y lo que no se pudo devolver sale como fallo.
func TestColaPausarYDevolver(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/queue/exhausted"):
			_, _ = w.Write([]byte(`{"data":[{"number":4,"title":"Uno\u001b[2J","history":[{"agent":"bot","tried":"reiniciar","why":"sigue igual\u001b[2J"}]}],"next_cursor":null}`))
		case strings.HasSuffix(r.URL.Path, "/queue/retry"):
			_, _ = w.Write([]byte(`{"done":[4],"skipped":[],"failed":[{"number":9,"message":"ese issue no está en la cola"}]}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, out, errs := correr(dir, "cola", "pausar", "o/p", "--motivo", "cierro la noche"); code != salidaBien || !strings.Contains(out, "Reparto pausado") {
		t.Fatalf("pausar: %d %q %s", code, out, errs)
	}
	if code, out, errs := correr(dir, "cola", "reanudar", "o/p"); code != salidaBien || !strings.Contains(out, "vuelve a repartir") {
		t.Fatalf("reanudar: %d %q %s", code, out, errs)
	}
	code, out, errs := correr(dir, "cola", "agotadas", "o/p")
	if code != salidaBien || !strings.Contains(out, "#4 Uno") || !strings.Contains(out, "Por qué no: sigue igual") {
		t.Fatalf("agotadas: %d %q %s", code, out, errs)
	}
	sinOrdenes(t, "cola agotadas", out)
	code, out, errs = correr(dir, "cola", "devolver", "o/p", "#4, 9")
	if code == salidaBien || !strings.Contains(out, "Vuelven a la cola: #4") || !strings.Contains(out, "No se devolvió #9") {
		t.Fatalf("devolver: %d %q %s", code, out, errs)
	}
	for _, quiero := range []string{
		`POST /api/v1/projects/o/p/queue/pause {"reason":"cierro la noche"}`,
		`DELETE /api/v1/projects/o/p/queue/pause `,
		`POST /api/v1/projects/o/p/queue/retry {"numbers":[4,9]}`,
	} {
		if !strings.Contains(strings.Join(vistas, "\n"), quiero) {
			t.Errorf("no se pidió %s en %q", quiero, vistas)
		}
	}
}
