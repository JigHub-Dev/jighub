package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «propuesta resumen --desde» pide el resumen de ese tramo y dice de qué versión a cuál es y qué archivo mezcla el tronco.
func TestPropuestaResumenDesde(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path + "?" + r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"version":3,"since":1,"files_total":1,"added":1,"files":[{"path":"a.go","op":"modify","added":1,"mixed":true}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "propuesta", "resumen", "o/p", "3", "--desde", "revision")
	if code != salidaBien || asked != "/api/v1/projects/o/p/proposals/3/review-summary?since=review" {
		t.Fatal(code, asked, errs)
	}
	if !strings.Contains(out, "de la versión 1 a la 3") || !strings.Contains(out, "el tronco también lo cambió") {
		t.Fatalf("salida: %s", out)
	}
	if code, _, errs := correr(dir, "propuesta", "resumen", "o/p", "3", "--desde", "ayer"); code == salidaBien || !strings.Contains(errs, "--desde") {
		t.Fatal(code, errs)
	}
}
