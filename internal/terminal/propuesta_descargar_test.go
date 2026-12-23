package terminal

import (
	"archive/tar"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// «propuesta descargar» deja la base con los archivos de la propuesta encima: el renombre quita el nombre de antes, lo
// ejecutable sigue siéndolo, y una ruta que convertiría la carpeta en una de jig no deja nada.
func TestPropuestaDescargar(t *testing.T) {
	base := tarDePrueba(t, []tar.Header{
		{Name: "p-7/viejo/a.txt", Typeflag: tar.TypeReg},
		{Name: "p-7/queda.txt", Typeflag: tar.TypeReg},
	}, "base\n")
	cambios := `{"path":"nuevo.txt","op":"rename"},{"path":"viejo/a.txt","op":"delete"},{"path":"run.sh","op":"add"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects/o/p/proposals/3":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"number":3,"version":2,"base_tx":7,"files":3,"changes":[`+cambios+`]}`)
		case "/api/v1/projects/o/p/archive/@7.tar.gz":
			_, _ = w.Write(base)
		case "/api/v1/projects/o/p/proposals/3/file":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("path") == "run.sh" {
				_, _ = io.WriteString(w, `{"executable":true,"encoding":"utf-8","content":"echo\n"}`)
				return
			}
			_, _ = io.WriteString(w, `{"encoding":"base64","content":"aG9sYQo="}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	en := t.TempDir()
	code, out, errs := correr(dir, "propuesta", "descargar", "o/p", "#3", "--en", en)
	if code != salidaBien || !strings.Contains(out, "No se ejecutó nada") {
		t.Fatalf("bajar: %d %q %s", code, out, errs)
	}
	destino := filepath.Join(en, "p-propuesta-3-v2")
	for ruta, quiere := range map[string]string{"queda.txt": "base\n", "nuevo.txt": "hola\n", "run.sh": "echo\n"} {
		if got, err := os.ReadFile(filepath.Join(destino, ruta)); err != nil || string(got) != quiere {
			t.Errorf("%s: %q %v", ruta, got, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(destino, "viejo")); !os.IsNotExist(err) {
		t.Errorf("lo de antes del renombre sigue: %v", err)
	}
	if st, err := os.Stat(filepath.Join(destino, "run.sh")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("run.sh no es ejecutable: %v", err)
	}
	if code, _, _ := correr(dir, "propuesta", "descargar", "o/p", "3", "--en", en); code != salidaUso {
		t.Errorf("pisó la carpeta: %d", code)
	}

	cambios = `{"path":".jig/folder.json","op":"add"}`
	otra := t.TempDir()
	if code, _, _ := correr(dir, "propuesta", "descargar", "o/p", "3", "--en", otra); code == salidaBien {
		t.Error("escribió una carpeta de jig")
	}
	if quedo, err := os.ReadDir(otra); err != nil || len(quedo) != 0 {
		t.Errorf("quedaron restos: %v %v", quedo, err)
	}
}
