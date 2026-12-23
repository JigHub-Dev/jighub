package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «issue plan» acepta el plan escrito como texto y manda el mismo JSON que con un archivo JSON.
func TestIssuePlanEnTexto(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":7,"url":"http://jighub/o/p/issues/7","tasks":[{"id":"api","number":8,"queued":true}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	texto := "# Exportar\n[api] Generar | talla: mediana | prioridad: alta\nBotón | tras: api\n"

	code, _, errs := correrCon(dir, texto, false, "issue", "plan", "o/p", "-")
	if code != salidaUso || !strings.Contains(errs, "Línea 2: prioridad solo vale en la cola") || len(vistas) != 0 {
		t.Fatalf("sin --cola: %d %s %v", code, errs, vistas)
	}
	code, out, errs := correrCon(dir, texto, false, "issue", "plan", "o/p", "-", "--cola")
	if code != salidaBien || !strings.Contains(out, "api → #8 (en la cola)") {
		t.Fatalf("con --cola: %d %q %s", code, out, errs)
	}
	want := `POST /api/v1/projects/o/p/issues/plan {"title":"Exportar","tasks":[{"id":"api","title":"Generar","queue":true,"priority":"alta","size":"mediana"},{"id":"2","title":"Botón","blocked_by":["api"],"queue":true}]}`
	if len(vistas) != 1 || vistas[0] != want {
		t.Errorf("pidió: %v", vistas)
	}
}
