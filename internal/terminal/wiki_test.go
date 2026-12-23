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

func TestWikiDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI()+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"abc","slug":"guia","title":"Guía","body":"# Uno\n","rev":3,"by":"ana","url":"https://x/y"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	archivo := filepath.Join(t.TempDir(), "guia.md")

	if code, _, errs := correr(dir, "pagina", "ver", "o/p", "guia", "--a", archivo); code != 0 {
		t.Fatalf("ver: %d %s", code, errs)
	}
	if got, err := os.ReadFile(archivo); err != nil || string(got) != "# Uno\n" {
		t.Fatalf("guardado: %q %v", got, err)
	}
	// Lo que ya existe no se pisa.
	if err := os.WriteFile(archivo, []byte("mío"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := correr(dir, "pagina", "ver", "o/p", "guia", "--a", archivo); code == 0 || !strings.Contains(errs, "ya existe") {
		t.Errorf("no guardar tiene que fallar y decir por qué: %d %s", code, errs)
	}
	if code, out, _ := correr(dir, "pagina", "ver", "o/p", "guia", "--a", filepath.Join(t.TempDir(), "no", "hay.md"), "--json"); code == 0 || out != "" {
		t.Errorf("con --json también falla: %d %s", code, out)
	}
	if got, _ := os.ReadFile(archivo); string(got) != "mío" {
		t.Errorf("pisó el archivo: %q", got)
	}
	if code, _, errs := correr(dir, "pagina", "editar", "o/p", "guia", "--version", "3", "--texto", "nuevo"); code != 0 {
		t.Fatalf("editar: %d %s", code, errs)
	}
	ultimo := pedido[len(pedido)-1]
	for _, quiero := range []string{"PATCH /api/v1/projects/o/p/wiki/pages/guia", `"base_rev":3`, `"page_id":"abc"`, `"body":"nuevo"`} {
		if !strings.Contains(ultimo, quiero) {
			t.Errorf("falta %q en %s", quiero, ultimo)
		}
	}
}

func TestWikiBorrarYRestaurarDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/deleted"):
			_, _ = io.WriteString(w, `{"data":[{"id":"abc","slug":"guia","title":"Guía","deleted_by":"ana"}]}`)
		case strings.HasSuffix(r.URL.Path, "/history"):
			_, _ = io.WriteString(w, `{"data":[{"rev":3,"by":"ana","note":"porque sí","kept":true}]}`)
		default:
			_, _ = io.WriteString(w, `{"id":"abc","slug":"guia","title":"Guía","body":"x","rev":3,"url":"https://x/y"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const base = "/api/v1/projects/o/p/wiki"
	for _, c := range []struct {
		args          []string
		pide, ensenia string
	}{
		{[]string{"pagina", "borrar", "o/p", "guia", "--version", "3"}, "DELETE " + base + "/pages/guia?base_rev=3&page_id=abc", "pagina restaurar o/p abc"},
		{[]string{"pagina", "borradas", "o/p"}, "GET " + base + "/deleted", "Guía"},
		{[]string{"pagina", "restaurar", "o/p", "abc"}, "POST " + base + "/deleted/abc/restore", "Restaurada"},
		{[]string{"pagina", "historia", "o/p", "guia"}, "GET " + base + "/pages/guia/history", "porque sí"},
		{[]string{"pagina", "volver", "o/p", "guia", "--a-revision", "1", "--version", "3"}, "POST " + base + "/pages/guia/restore", "Guardada"},
		{[]string{"pagina", "cambios", "o/p"}, "GET " + base + "/changes", "La wiki no tiene cambios"},
		{[]string{"pagina", "enlazan", "o/p", "inicio"}, "GET " + base + "/pages/inicio/backlinks", "Ninguna página enlaza"},
		{[]string{"pagina", "actualizar-enlaces", "o/p", "inicio"}, "POST " + base + "/pages/inicio/relink", "No había enlaces"},
		{[]string{"pagina", "rotos", "o/p"}, "GET " + base + "/broken-links", "No hay enlaces rotos"},
		{[]string{"pagina", "comparar", "o/p", "guia"}, "GET " + base + "/pages/guia/compare", "De la versión"},
		{[]string{"pagina", "comparar", "o/p", "guia", "--de", "1", "--a", "3"}, "GET " + base + "/pages/guia/compare?from=1&to=3", "De la versión"},
		{[]string{"pagina", "ver", "o/p", "guia", "--revision", "2"}, "GET " + base + "/pages/guia/versions/2", "Guía"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != 0 || !strings.Contains(out, c.ensenia) {
			t.Errorf("%v: %d %s %s", c.args, code, out, errs)
		}
		if ultimo := pedido[len(pedido)-1]; ultimo != c.pide {
			t.Errorf("%v pidió %q", c.args, ultimo)
		}
	}
}

func TestBuscarEnTodasLasWikisDesdeLaTerminal(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"org":"o","project":"p","slug":"guia","title":"Guía","snippet":"cómo se despliega"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "buscar-wiki", "despliega", "--organizacion", "o")
	if code != 0 || pedido != "/api/v1/search/wiki?org=o&q=despliega" {
		t.Fatalf("%d %q %s", code, pedido, errs)
	}
	for _, quiero := range []string{"o/p", "guia", "cómo se despliega"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %s", quiero, out)
		}
	}
}

func TestImportarUnaCarpetaALaWiki(t *testing.T) {
	var pedido, tipo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido, tipo = r.Method+" "+r.URL.RequestURI(), r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":1,"existing":0,"images":0,"skipped":[],"left":[]}`)
	}))
	defer srv.Close()
	carpeta := t.TempDir()
	if err := os.WriteFile(filepath.Join(carpeta, "Home.md"), []byte("hola"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := correr(conSesion(t, srv.URL), "pagina", "importar", "o/p", carpeta)
	if code != 0 || pedido != "POST /api/v1/projects/o/p/wiki/import" || tipo != "application/zip" || !strings.Contains(out, "Páginas nuevas: 1") {
		t.Fatalf("%d %q %q %s %s", code, pedido, tipo, out, errs)
	}
}

func TestCambiarUnTrozoDeUnaPaginaDesdeLaTerminal(t *testing.T) {
	var ultimo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		ultimo = r.Method + " " + r.URL.RequestURI() + " " + string(cuerpo)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"abc","slug":"guia","title":"Guía","body":"x","rev":4,"url":"https://x/y"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, _, errs := correr(dir, "pagina", "editar", "o/p", "guia", "--version", "3", "--buscar", "viejo", "--por", "nuevo", "--todas")
	if code != 0 || !strings.Contains(ultimo, `"edits":[{"all":true,"new":"nuevo","old":"viejo"}]`) || strings.Contains(ultimo, `"body"`) {
		t.Fatalf("%d %s %s", code, errs, ultimo)
	}
	for _, mal := range [][]string{
		{"--buscar", "viejo"},
		{"--por", "nuevo"},
		{"--todas", "--titulo", "T"},
		{"--buscar", "viejo", "--por", "nuevo", "--texto", "todo"},
	} {
		if code, _, _ := correr(dir, append([]string{"pagina", "editar", "o/p", "guia", "--version", "3"}, mal...)...); code == 0 {
			t.Errorf("%v no debió valer", mal)
		}
	}
}

func TestChoqueYCambioDeDireccionDeUnaPaginaDesdeLaTerminal(t *testing.T) {
	choque := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if choque && r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"version_changed","message":"No se guardó nada.","details":{"rev":5}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"abc","slug":"otra","title":"Otra","body":"x","rev":4,"url":"https://x/y"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	args := []string{"pagina", "editar", "o/p", "guia", "--version", "3", "--titulo", "Otra"}
	if code, out, errs := correr(dir, args...); code != 0 || !strings.Contains(out, "pagina actualizar-enlaces o/p otra") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	choque = true
	code, _, errs := correr(dir, args...)
	if code == 0 || !strings.Contains(errs, "pagina comparar o/p guia --de 3") || strings.Contains(errs, "propuesta") {
		t.Fatalf("%d %s", code, errs)
	}
}
