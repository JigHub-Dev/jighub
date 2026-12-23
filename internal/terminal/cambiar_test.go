package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenDeArchivoCambiar(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vista = strings.TrimSpace(r.Method + " " + r.URL.RequestURI() + " " + string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":7,"url":"u"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "archivo", "cambiar", "o/p", "a.go", "--buscar", "uno", "--por", "dos", "--todas", "--base", "@5")
	quiero := `POST /api/v1/projects/o/p/commits {"base_tx":5,"files":[{"edits":[{"all":true,"new":"dos","old":"uno"}],"path":"a.go"}],"motive":"Editar a.go"}`
	if code != salidaBien || vista != quiero || !strings.Contains(out, "Entró @7.") {
		t.Errorf("%d %q %q %s", code, vista, out, errs)
	}
	vista = ""
	if code, _, _ := correr(dir, "archivo", "cambiar", "o/p", "a.go", "--buscar", "uno"); code == salidaBien || vista != "" {
		t.Errorf("sin --por no se manda nada: %d %q", code, vista)
	}
}
