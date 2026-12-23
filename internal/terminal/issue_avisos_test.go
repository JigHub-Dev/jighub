package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSeguirIssuesYSusPlantillasDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedido = append(pedido, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "ajeno"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"No existe ese proyecto o no tienes acceso."}}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/issue-templates"):
			_, _ = io.WriteString(w, `{"templates":[{"template":"fallo.md","name":"Fallo","about":"Algo no va","labels":["bug"]}]}`)
		case strings.HasSuffix(r.URL.Path, "/issue-types"):
			_, _ = io.WriteString(w, `{"data":[{"name":"Error"}]}`)
		default:
			_, _ = io.WriteString(w, `{"state":"muted"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args         []string
		pide, quiero string
	}{
		{[]string{"issue", "seguir", "o/p", "#3"}, `PUT /api/v1/projects/o/p/issues/3/subscription {"state":"subscribed"}`, "Sigues"},
		{[]string{"issue", "silenciar", "o/p", "3"}, `PUT /api/v1/projects/o/p/issues/3/subscription {"state":"muted"}`, "silenciado"},
		{[]string{"issue", "dejar", "o/p", "3"}, "DELETE /api/v1/projects/o/p/issues/3/subscription", "Ya no"},
		{[]string{"issue", "plantillas", "o/p"}, "GET /api/v1/projects/o/p/issue-templates", "fallo.md  Fallo  Algo no va  bug"},
		{[]string{"issue", "tipos", "o/p"}, "GET /api/v1/projects/o/p/issue-types", "Error"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		if ultimo := pedido[len(pedido)-1]; ultimo != c.pide {
			t.Errorf("%v pidió %s", c.args, ultimo)
		}
		if !strings.Contains(out, c.quiero) {
			t.Errorf("%v: %q", c.args, out)
		}
	}
	if code, _, _ := correr(dir, "issue", "seguir", "ajeno/p", "3"); code != salidaNoExiste {
		t.Errorf("ajeno: %d", code)
	}
}
