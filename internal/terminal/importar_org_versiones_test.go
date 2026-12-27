package terminal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Las versiones se montan en el @N que guarda lo mismo, publicadas sin avisos; una programada se queda en borrador, la que
// ya existe no se toca y las de un tronco van a mano.
func TestOrgImportarVersiones(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	repo := filepath.Join(t.TempDir(), "origen")
	bundle := filepath.Join(t.TempDir(), "historia.bundle")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ana", "-c", "user.email=ana@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q")
	git(repo, "symbolic-ref", "HEAD", "refs/heads/main")
	for _, n := range []string{"uno", "dos"} {
		git(repo, "commit", "-q", "--allow-empty", "-m", n)
	}
	git(repo, "bundle", "create", bundle, "main")
	historia, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	suma := sha256.Sum256([]byte("binario"))
	sumaHex := hex.EncodeToString(suma[:])

	var mu sync.Mutex
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		vistas = append(vistas, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo)))
		w.Header().Set("Content-Type", "application/json")
		ruta := "/api/v1/projects/nueva/uno"
		switch {
		case r.URL.Path == "/api/v1/user/upload":
			_, _ = io.WriteString(w, `{"jig_remote":"https://jig.example.com"}`)
		case r.Method == http.MethodGet && r.URL.Path == ruta:
			_, _ = io.WriteString(w, `{"org":"nueva","slug":"uno","jig_project":"uno","visibility":"private"}`)
		case r.URL.Path == ruta+"/changes":
			_, _ = io.WriteString(w, `{"data":[{"tx":2}]}`)
		case r.Method == http.MethodGet && r.URL.Path == ruta+"/releases/vieja":
			_, _ = io.WriteString(w, `{}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, ruta+"/releases/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"no"}}`)
		case r.Method == http.MethodPost && r.URL.Path == ruta+"/releases/v1/assets/a.bin":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"name":"a.bin","sha256":"`+sumaHex+`"}`)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	cfg := conSesion(t, srv.URL)

	carpeta := t.TempDir()
	if err := os.WriteFile(filepath.Join(carpeta, "organizacion-acme-20300101-0000.json"), []byte(mudanzaJSONPrueba), 0o600); err != nil {
		t.Fatal(err)
	}
	version := func(tag, resto string) string {
		return `{"etiqueta":"` + tag + `","titulo":"` + tag + `",` + resto + `}`
	}
	zipUno := mudanzaZipPrueba(t, map[string]string{
		"historia.bundle": string(historia),
		"indice.json":     `{"historia_del_codigo":{"hasta":2},"versiones":[{},{},{},{}]}`,
		"versiones/v1.json": version("v1", `"tronco":"principal","cambio":2,"creada":"2025-01-02T03:04:05Z","publicada":"2025-01-02T03:04:05Z",
			"marcada_como_ultima":true,"adjuntos":[{"nombre":"a.bin","bytes":7,"sha256":"`+sumaHex+`","ruta":"versiones/adjuntos/v1/a.bin"}]`),
		"versiones/v1.md":             "Notas.",
		"versiones/adjuntos/v1/a.bin": "binario",
		"versiones/v2.json": version("v2", `"tronco":"principal","cambio":2,"creada":"2025-02-01T00:00:00Z","borrador":true,
			"publicacion_programada":"2031-01-01T00:00:00Z","adjuntos":[]`),
		"versiones/v2.md":      "",
		"versiones/vieja.json": version("vieja", `"tronco":"principal","cambio":1,"creada":"2024-01-01T00:00:00Z","adjuntos":[]`),
		"versiones/p1.json":    version("p1", `"tronco":"v1","cambio":3,"creada":"2025-03-01T00:00:00Z","adjuntos":[]`),
	})
	if err := os.WriteFile(filepath.Join(carpeta, "proyecto-acme-uno.zip"), zipUno, 0o600); err != nil {
		t.Fatal(err)
	}

	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"org", "importar", carpeta, "nueva", "--sin-codigo", "--completar", "--si"},
		Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores, Maquina: "prueba", Sistema: "prueba",
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		},
		Jig: func(_ context.Context, _ string, a ...string) ([]byte, error) {
			if i := slices.Index(a, "export"); i > 0 && a[i-1] == "git" {
				git(a[i+1], "fetch", "-q", bundle, "+refs/heads/main:refs/heads/main")
			}
			return []byte(`{"ok":true,"result":[]}`), nil
		}})
	if code != salidaBien {
		t.Fatalf("%d %s %s", code, salida.String(), errores.String())
	}
	base := "/api/v1/projects/nueva/uno/releases"
	for _, quiero := range []string{
		"POST " + base + ` {"notes":"Notas.","prerelease":false,"tag":"v1","title":"v1","tx":2}`,
		"POST " + base + "/v1/assets/a.bin binario",
		"POST " + base + "/v1/publish?created_at=2025-01-02T03%3A04%3A05Z&imported=true&latest=true&published_at=2025-01-02T03%3A04%3A05Z",
		"PATCH " + base + `/v2 {"notes":""}`,
	} {
		if !slices.Contains(vistas, quiero) {
			t.Errorf("falta %q en %q", quiero, vistas)
		}
	}
	for _, v := range vistas {
		if strings.Contains(v, "/schedule") || strings.Contains(v, "v2/publish") || (strings.Contains(v, "vieja") && !strings.HasPrefix(v, "GET ")) ||
			(strings.HasPrefix(v, "POST ") && strings.Contains(v, `"tag":"p1"`)) {
			t.Errorf("no debía pedirse: %s", v)
		}
	}
	for _, quiero := range []string{"estaba programada", "sale del tronco v1", "ya estaba, no se toca"} {
		if !strings.Contains(salida.String(), quiero) {
			t.Errorf("falta %q en %s", quiero, salida.String())
		}
	}
}
