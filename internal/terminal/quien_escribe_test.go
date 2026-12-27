package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVerDiceQuienEscribe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/relations"):
			_, _ = io.WriteString(w, `{"data":[{"user":"ana","relation":"first_time","label":"Primera vez"}]}`)
		case strings.HasSuffix(r.URL.Path, "/verdicts"):
			_, _ = io.WriteString(w, `{}`)
		case strings.Contains(r.URL.Path, "/issues/"):
			extra := ""
			if r.URL.Query().Get("author_relation") == "true" {
				extra = `,"author_relation":{"user":"ana","relation":"first_time","label":"Primera vez"}`
			}
			_, _ = io.WriteString(w, `{"number":4,"title":"No arranca","state":"open","author":{"handle":"ana"}`+extra+`}`)
		default:
			_, _ = io.WriteString(w, `{"number":3,"title":"Una guía","state":"open","version":1,"author":"ana"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{{"issue", "ver", "o/p", "4"}, {"propuesta", "ver", "o/p", "3"}} {
		code, out, errs := correr(dir, args...)
		if code != 0 || !strings.Contains(out, "@ana, en este proyecto: Primera vez.") || !strings.Contains(out, "propuestas o/p --autor ana --estado all") {
			t.Errorf("%v: %d %s %s", args, code, out, errs)
		}
	}
	// Con --json sale la respuesta tal cual: no se pide lo que solo sirve para pintarla.
	if code, out, errs := correr(dir, "issue", "ver", "o/p", "4", "--json"); code != 0 || strings.Contains(out, "author_relation") {
		t.Errorf("--json: %d %s %s", code, out, errs)
	}
}
