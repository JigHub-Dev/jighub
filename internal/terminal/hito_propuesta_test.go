package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «hito ver» dice cuántas propuestas lleva el hito, y no dice nada si no lleva ninguna.
func TestHitoVerDiceSusPropuestas(t *testing.T) {
	respuesta := `{"milestone":{"id":"00000000-0000-0000-0000-000000000001","title":"1.0","state":"open"},"page":1,"pages":1,"issues":[],` +
		`"proposals":{"open":2,"merged":3,"closed":1,"items":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, respuesta)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "hito", "ver", "o/p", "00000000-0000-0000-0000-000000000001")
	if code != salidaBien || !strings.Contains(out, "Propuestas: 2 abiertas, 3 unidas, 1 cerradas sin unir") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
	respuesta = `{"milestone":{"id":"00000000-0000-0000-0000-000000000001","title":"1.0","state":"open"},"page":1,"pages":1,"issues":[],"proposals":{"items":[]}}`
	if code, out, errs := correr(dir, "hito", "ver", "o/p", "00000000-0000-0000-0000-000000000001"); code != salidaBien || strings.Contains(out, "Propuestas:") {
		t.Fatalf("sin propuestas: %d %q %s", code, out, errs)
	}
}
