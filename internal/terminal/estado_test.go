package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// servidorDeEstado contesta las cuatro listas; las rutas de `estados` contestan ese estado HTTP.
func servidorDeEstado(t *testing.T, estados map[string]int) (string, *[]string) {
	t.Helper()
	pedido := &[]string{}
	var mu sync.Mutex // llegan a la vez
	hostilJSON, err := json.Marshal(hostil)
	if err != nil {
		t.Fatal(err)
	}
	cuerpos := map[string]string{
		"/api/v1/user/waiting": `{"items":[{"kind":"pedida","org":"o","project":"p","ask":` + string(hostilJSON) + `},
			{"kind":"cambio","org":"o","project":"p","ask":"Revisa @12"}],"total":2}`,
		"/api/v1/user/notifications": `{"data":[{"id":"41","kind":"mencion","project":"o/p","title":"Te nombraron"}],"next_cursor":"abc"}`,
		"/api/v1/proposals":          `{"data":[{"org":"o","project":"p","number":5,"title":"Mi propuesta"}]}`,
		"/api/v1/search/issues":      `{"data":[{"type":"issue","org":"o","project":"q","issue":{"number":7,"title":"Arreglar la guía"}}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*pedido = append(*pedido, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if estado := estados[r.URL.Path]; estado != 0 {
			w.WriteHeader(estado)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No puedes."}}`)
			return
		}
		_, _ = io.WriteString(w, cuerpos[r.URL.Path])
	}))
	t.Cleanup(srv.Close)
	return srv.URL, pedido
}

func TestEstadoJuntaLoQueMeToca(t *testing.T) {
	url, pedido := servidorDeEstado(t, nil)
	dir := conSesion(t, url)

	code, out, errs := correr(dir, "estado")
	if code != salidaBien {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	sinOrdenes(t, "estado", out)
	for _, quiero := range []string{"Esperan por ti (2):", "o/p  Revisa @12", "[41] mencion  o/p  Te nombraron", "jh avisos",
		"o/p #5  Mi propuesta", "o/q #7  Arreglar la guía"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en:\n%s", quiero, out)
		}
	}
	junto := strings.Join(*pedido, "\n")
	for _, quiero := range []string{"GET /api/v1/user/waiting?limit=5", "GET /api/v1/user/notifications?limit=5",
		"GET /api/v1/proposals?limit=5&state=open&ver=mias", "GET /api/v1/search/issues?limit=5&q=is%3Aopen+is%3Aissue+asignado%3Ayo"} {
		if !strings.Contains(junto, quiero) {
			t.Errorf("falta %q en:\n%s", quiero, junto)
		}
	}

	code, out, _ = correr(dir, "estado", "--limite", "1")
	if code != salidaBien || strings.Contains(out, "Revisa @12") || !strings.Contains(out, "jh espera-por-mi") {
		t.Errorf("con límite: %d\n%s", code, out)
	}

	code, out, errs = correr(dir, "estado", "--json")
	var x map[string]json.RawMessage
	if code != salidaBien || json.Unmarshal([]byte(out), &x) != nil || len(x) != 4 || x["waiting"] == nil || x["issues"] == nil {
		t.Errorf("json: %d %q %q", code, out, errs)
	}

	if code, _, _ := correr(dir, "estado", "--limite", "0"); code != salidaUso {
		t.Errorf("límite cero: %d", code)
	}
}

func TestEstadoSigueSinUnPermiso(t *testing.T) {
	url, _ := servidorDeEstado(t, map[string]int{"/api/v1/user/notifications": http.StatusForbidden})
	code, out, errs := correr(conSesion(t, url), "estado")
	if code != salidaBien || !strings.Contains(out, "Avisos sin atender: no se pudo leer.") || !strings.Contains(out, "o/p #5") {
		t.Errorf("%d %q %q", code, out, errs)
	}

	// Sin sesión válida no se enseña media pantalla.
	url, _ = servidorDeEstado(t, map[string]int{"/api/v1/proposals": http.StatusUnauthorized})
	code, out, _ = correr(conSesion(t, url), "estado")
	if code == salidaBien || strings.Contains(out, "Esperan por ti") {
		t.Errorf("con 401: %d %q", code, out)
	}
}
