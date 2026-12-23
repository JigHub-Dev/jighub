package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenesDeMover(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vista = strings.TrimSpace(r.Method + " " + r.URL.RequestURI() + " " + string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":7,"base_tx":6}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const ruta = "POST /api/v1/projects/o/p/move "
	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"archivo", "mover", "o/p", "a.go", "b/a.go"}, ruta + `{"path":"a.go","to":"b/a.go"}`},
		{[]string{"archivo", "mover", "o/p", "docs", "manual", "--ver", "--visto", "@5"}, ruta + `{"base_tx":5,"dry_run":true,"path":"docs","to":"manual"}`},
		{[]string{"archivo", "duplicar", "o/p", "docs", "docs-v2"}, ruta + `{"copy":true,"path":"docs","to":"docs-v2"}`},
		{[]string{"archivo", "ejecutable", "o/p", "run.sh"}, ruta + `{"executable":true,"path":"run.sh"}`},
		{[]string{"archivo", "ejecutable", "o/p", "run.sh", "--quitar"}, ruta + `{"executable":false,"path":"run.sh"}`},
		{[]string{"archivo", "eliminar", "o/p", "docs", "--motivo", "sobra", "--borrado-masivo"}, ruta + `{"allow_mass_delete":true,"delete":true,"motive":"sobra","path":"docs"}`},
	} {
		if code, _, errs := correr(dir, c.args...); code != salidaBien || vista != c.pide {
			t.Errorf("%v: %d %q %s", c.args, code, vista, errs)
		}
	}
}
