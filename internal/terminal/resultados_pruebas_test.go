package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestAnalisisPruebasEnsenaLaSalidaDeLoQueFalla(t *testing.T) {
	var larga []string
	for i := 1; i <= 100; i++ {
		larga = append(larga, "traza-"+strconv.Itoa(i)+".")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/tests") {
			_, _ = io.WriteString(w, `{}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tests": 2, "failed": 2, "data": []map[string]any{
			{"name": "corta", "status": "failed", "detail": "esperaba 1\n" + hostil},
			{"name": "larga", "status": "error", "detail": strings.Join(larga, "\n")},
		}})
	}))
	t.Cleanup(srv.Close)

	code, out, errb := correr(conSesion(t, srv.URL), "analisis", "pruebas", "acme/api", "propuesta:3")
	if code != 0 {
		t.Fatalf("código %d: %s", code, errb)
	}
	sinOrdenes(t, "analisis pruebas", out)
	for _, quiero := range []string{"  | esperaba 1\n", "  | traza-1.\n", "  | traza-100.\n", "60 líneas", "--json"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en:\n%s", quiero, out)
		}
	}
	if strings.Contains(out, "traza-50.") {
		t.Errorf("la salida larga no se recortó:\n%s", out)
	}
}
