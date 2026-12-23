package terminal

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestMismoArchivo(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "a.tgz")
	const huella = "BA7816BF8F01CFEA414140DE5DAE2223B00361A396177A9CB410FF61F20015AD" // de «abc»
	if _, existe := mismoArchivo(ruta, huella); existe {
		t.Fatal("no había nada")
	}
	if err := os.WriteFile(ruta, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if igual, existe := mismoArchivo(ruta, huella); !igual || !existe {
		t.Errorf("el mismo: %v %v", igual, existe)
	}
	if igual, existe := mismoArchivo(ruta, "00"); igual || !existe {
		t.Errorf("otro: %v %v", igual, existe)
	}
}

func TestPaqueteBajarConElNombreDeLaLista(t *testing.T) {
	const huella = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // de «abc»
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects/o/p/packages":
			_, _ = w.Write([]byte(`{"data":[{"format":"generic","name":"@o/util","project":"p"}]}`))
		case "/api/v1/projects/o/p/packages/generic/util":
			_, _ = w.Write([]byte(`{"versions":[{"version":"1.0.0","file":"a.txt","size":3,"sha256":"` + huella +
				`","download_url":"` + base + `/o/p/paquetes/generic/util/descargar/1.0.0"}]}`))
		case "/o/p/paquetes/generic/util/descargar/1.0.0":
			_, _ = w.Write([]byte("abc"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	dir, en := conSesion(t, srv.URL), t.TempDir()
	for _, pedido := range []string{"util", "@o/util"} {
		if code, out, errs := correr(dir, "paquete", "bajar", "o/p", "--en", en, "--paquete", pedido); code != salidaBien {
			t.Errorf("%s: %d %q %s", pedido, code, out, errs)
		}
	}
	if b, err := os.ReadFile(filepath.Join(en, "generic", "@o", "util", "1.0.0", "a.txt")); err != nil || string(b) != "abc" {
		t.Errorf("%q %v", b, err)
	}
	if code, out, errs := correr(dir, "paquete", "bajar", "o/p", "--en", en, "--version", "1.0.0"); code != salidaBien {
		t.Errorf("por versión: %d %q %s", code, out, errs)
	}
	if code, _, errs := correr(dir, "paquete", "bajar", "o/p", "--en", en, "--version", "9"); code != salidaNoExiste {
		t.Errorf("versión que no hay: %d %s", code, errs)
	}
}

func TestRutaDePaquete(t *testing.T) {
	got, ok := rutaDePaquete("d", "npm", "@acme/util", "1.0.0", "util-1.0.0.tgz")
	if want := filepath.Join("d", "npm", "@acme", "util", "1.0.0", "util-1.0.0.tgz"); !ok || got != want {
		t.Errorf("%q %v", got, ok)
	}
	for _, malo := range [][4]string{{"npm", "../x", "1", "a"}, {"npm", "a//b", "1", "a"}, {"npm", "a", "..", "a"}, {"npm", "a", "1", "a/b"}, {"npm", "a", "1", ".oculto"}} {
		if ruta, ok := rutaDePaquete("d", malo[0], malo[1], malo[2], malo[3]); ok {
			t.Errorf("%v dio %q", malo, ruta)
		}
	}
}
