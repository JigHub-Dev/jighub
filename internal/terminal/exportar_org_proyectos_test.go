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

// Usa la exportación lista, pide la que falta y, al repetir, no vuelve a pedir lo que ya está en la carpeta.
func TestExportarTodosLosProyectos(t *testing.T) {
	const zip = "PK-de-prueba"
	pedidas := 0
	lista := `{"id":"e1","state":"ready","bytes":12,"created_at":"2026-12-22T00:00:00Z"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/orgs/acme/export":
			_, _ = io.WriteString(w, `{"proyectos":[{"nombre_corto":"web"},{"nombre_corto":"api"}]}`)
		case "GET /api/v1/projects/acme/web/exports":
			_, _ = io.WriteString(w, `{"data":[`+lista+`]}`)
		case "GET /api/v1/projects/acme/api/exports":
			_, _ = io.WriteString(w, `{"data":[]}`)
		case "POST /api/v1/projects/acme/api/exports":
			pedidas++
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, lista)
		case "GET /api/v1/projects/acme/web/exports/e1/file", "GET /api/v1/projects/acme/api/exports/e1/file":
			_, _ = io.WriteString(w, zip)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	dir, destino := conSesion(t, srv.URL), t.TempDir()
	for range 2 {
		code, out, errs := correr(dir, "org", "exportar-proyectos", "acme", "--en", destino)
		if code != 0 {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		// Dice lo siguiente sin ensuciar la salida: por el error estándar.
		if !strings.Contains(errs, "LEEME.md") || !strings.Contains(errs, "jh org exportar acme") || strings.Contains(out, "LEEME.md") {
			t.Errorf("siguiente paso: salida %q, error %q", out, errs)
		}
	}
	for _, nombre := range []string{"proyecto-acme-web.zip", "proyecto-acme-api.zip"} {
		if b, err := os.ReadFile(filepath.Join(destino, nombre)); err != nil || string(b) != zip {
			t.Errorf("%s: %q %v", nombre, b, err)
		}
	}
	if pedidas != 1 {
		t.Errorf("se pidió %d veces", pedidas)
	}
}
