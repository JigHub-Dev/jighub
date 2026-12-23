package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «issue abrir» lo manda todo en una petición y dice cómo quedó.
func TestIssueAbrirClasificado(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":7,"url":"u","milestone":"v1","parent":2,"blocked_by":[{"number":3,"state":"open"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "issue", "abrir", "o/p", "--titulo", "T", "--etiquetas", "a, b", "--responsables", "@ana", "--hito", "v1",
		"--vence", "2030-01-02", "--padre", "#2", "--bloqueado-por", "3")
	const pide = `POST /api/v1/projects/o/p/issues {"assignees":["ana"],"blocked_by":[3],"due_on":"2030-01-02","labels":["a","b"],"milestone":"v1","parent":2,"title":"T"}`
	if code != salidaBien || visto != pide {
		t.Fatalf("%d %q %s", code, visto, errs)
	}
	for _, want := range []string{"Abierto el issue #7", "Hito: v1", "Parte de #2.", "Lo bloquea #3 (abierto)."} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %q", want, out)
		}
	}
}
