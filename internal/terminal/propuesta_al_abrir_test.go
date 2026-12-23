package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestPropuestaAbrirConEtiquetasYRevisores(t *testing.T) {
	var hechas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		hechas = append(hechas, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api/v1/projects/o/p/"))
		if strings.HasSuffix(r.URL.Path, "/reviewers") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid","message":"No puede revisar."}}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":9,"version":1}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "propuesta", "abrir", "o/p", "--titulo", "Una", "--base", "@1", "--borrar", "a.txt",
		"--etiquetas", "bug, ux", "--responsables", "ana", "--revisores", "beto")
	if code == 0 || !strings.Contains(out, "#9") || !strings.Contains(errs, "#9 quedó abierta") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	want := []string{"POST proposals", "PUT proposals/9/labels/bug", "PUT proposals/9/labels/ux", "POST proposals/9/assignees", "POST proposals/9/reviewers"}
	if !slices.Equal(hechas, want) {
		t.Fatalf("%q", hechas)
	}
}
