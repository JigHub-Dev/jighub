package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// `proyecto descargar` escribe el archivo entero o nada, no pisa sin --sobrescribir y no sigue redirecciones con el token.
func TestProyectoDescargar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tokenAgente {
			t.Errorf("sin el token: %s", r.URL.Path)
		}
		if q := r.URL.Query().Get("path"); q != "" {
			if r.URL.Path != "/api/v1/projects/o/p/archive/punta.tar.gz" || q != "src/año nuevo" {
				t.Errorf("carpeta: %s path=%q", r.URL.Path, q)
			}
			w.Header().Set("Content-Disposition", `attachment; filename="p-src-@7.tar.gz"`)
			_, _ = io.WriteString(w, "carpeta")
			return
		}
		switch r.URL.Path {
		case "/api/v1/projects/o/p/archive/punta.tar.gz":
			// Del nombre del servidor solo vale el @N: la ruta que proponga no se usa.
			w.Header().Set("Content-Disposition", `attachment; filename="../../otro-@7.tar.gz"`)
			_, _ = io.WriteString(w, "punta")
		case "/api/v1/projects/o/p/archive/verde.zip":
			w.Header().Set("Content-Disposition", `attachment; filename="p-verde-@5.zip"`)
			_, _ = io.WriteString(w, "verde")
		case "/api/v1/projects/o/p/archive/@3.tar.gz":
			http.Redirect(w, r, "/api/v1/projects/o/q/archive/@3.tar.gz", http.StatusTemporaryRedirect)
		case "/api/v1/projects/o/p/archive/@4.tar.gz":
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "a medias")
		default:
			t.Errorf("no se esperaba %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := conSesion(t, srv.URL)
	dir := t.TempDir()
	t.Chdir(dir)
	hay := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q %v, quería %q", name, got, err, want)
		}
	}

	for _, c := range []struct {
		args          []string
		name, content string
	}{
		{[]string{"proyecto", "descargar", "o/p"}, "p-@7.tar.gz", "punta"},
		{[]string{"proyecto", "descargar", "o/p", "@verde", "--zip"}, "p-verde-@5.zip", "verde"},
		{[]string{"proyecto", "descargar", "o/p", "verde", "--zip", "-o", "codigo.zip"}, "codigo.zip", "verde"},
	} {
		if code, out, errs := correr(cfg, c.args...); code != salidaBien {
			t.Fatalf("%v: %d %s %s", c.args, code, out, errs)
		}
		hay(c.name, c.content)
	}

	if err := os.WriteFile("mio", []byte("mío"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := correr(cfg, "proyecto", "descargar", "o/p", "-o", "mio"); code != salidaUso {
		t.Errorf("pisar sin pedirlo: %d", code)
	}
	hay("mio", "mío")
	if code, _, errs := correr(cfg, "proyecto", "descargar", "o/p", "-o", "mio", "--sobrescribir"); code != salidaBien {
		t.Errorf("--sobrescribir: %d %s", code, errs)
	}
	hay("mio", "punta")

	// --carpeta manda ?path= y la carpeta va en el nombre del archivo.
	if code, _, errs := correr(cfg, "proyecto", "descargar", "o/p", "--carpeta", "/src/año nuevo/"); code != salidaBien {
		t.Errorf("--carpeta: %d %s", code, errs)
	}
	hay("p-src-año nuevo-@7.tar.gz", "carpeta")
	for _, mala := range []string{"", "/", "../x", "src//web"} {
		if code, _, _ := correr(cfg, "proyecto", "descargar", "o/p", "--carpeta", mala); code != salidaUso {
			t.Errorf("--carpeta %q: %d", mala, code)
		}
	}

	for _, ref := range []string{"3", "@4"} {
		if code, _, _ := correr(cfg, "proyecto", "descargar", "o/p", ref, "-o", "no.tar.gz"); code != salidaServidor {
			t.Errorf("%s: %d", ref, code)
		}
	}
	if code, _, _ := correr(cfg, "proyecto", "descargar", "o/p", "../x"); code != salidaUso {
		t.Errorf("un pedido raro: %d", code)
	}
	entradas, err := os.ReadDir(dir)
	if err != nil || len(entradas) != 5 {
		t.Errorf("quedan %d archivos (%v), quería 5: ni temporales ni descargas a medias", len(entradas), err)
	}
}
