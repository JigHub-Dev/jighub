package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportarIssuesDesdeLaTerminal(t *testing.T) {
	var pedidos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedidos = append(pedidos, r.Method+" "+r.URL.Path+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/acme/de-otro/issue-source-imports" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"El token no permite esto."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"abc","source":"csv","repo":"x.csv","state":"running","created":1}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	archivo := filepath.Join(t.TempDir(), "x.csv")
	if err := os.WriteFile(archivo, []byte("Summary\nUno\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := correr(dir, "issue", "importar-csv", "acme/app", archivo, "--columnas", "titulo=Summary;etiquetas=Labels", "--asignar", "Pérez, Juan=ana")
	if code != 0 || !strings.Contains(out, "abc") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	for _, parte := range []string{`"content":"U3VtbWFyeQpVbm8K"`, `"columns":{"labels":["Labels"],"title":"Summary"}`, `"assignees":{"Pérez, Juan":"ana"}`} {
		if !strings.Contains(pedidos[0], parte) {
			t.Errorf("falta %s en %s", parte, pedidos[0])
		}
	}
	if code, _, _ := correr(dir, "issue", "importacion", "acme/app", "ultima"); code != 0 || !strings.HasPrefix(pedidos[1], "GET /api/v1/projects/acme/app/issue-source-imports/latest") {
		t.Errorf("estado: %d %s", code, pedidos[1])
	}
	// Sin permiso: sale con 4.
	if code, _, _ := correr(dir, "issue", "importar", "acme/de-otro", "github", "--repo", "a/b"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
	// Un token del origen no tiene opción, y una dirección que lo lleva no sale de la máquina.
	antes := len(pedidos)
	for _, args := range [][]string{
		{"issue", "importar", "acme/app", "github", "--repo", "a/b", "--token", "x"},
		{"issue", "importar", "acme/app", "gitlab", "--repo", "https://u:clave@gitlab.example.com/a/b"},
	} {
		if code, _, _ := correr(dir, args...); code != salidaUso {
			t.Errorf("%v: %d", args, code)
		}
	}
	if len(pedidos) != antes {
		t.Errorf("se pidió algo: %v", pedidos[antes:])
	}
}
