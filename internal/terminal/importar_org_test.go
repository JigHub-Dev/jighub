package terminal

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

const mudanzaJSONPrueba = `{"direccion":"https://vieja.example/acme","recortado":[],
"organizacion":[{"nombre_corto":"acme","nombre":"Acme","descripcion":"d","web":"","presentacion":""}],
"equipos":[{"nombre_corto":"nucleo","nombre":"Núcleo","descripcion":"","dentro_de":null,"miembros":[{"usuario":"ana"},{"usuario":"beto"}],"reparto_de_revisiones":{"forma":"carga","a_cuantas":2}}],
"proyectos":[{"nombre_corto":"uno","nombre":"Uno","descripcion":"el primero","visibilidad":"public","temas":["go"],"web":"","propiedades":{}}],
"webhooks":[{"nombre":"ci"}],"miembros":[{"usuario":"ana"}]}`

// mudanzaZipPrueba es un zip con esas entradas.
func mudanzaZipPrueba(t *testing.T, entradas map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for nombre, texto := range entradas {
		w, err := zw.Create(nombre)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, texto); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOrgImportar(t *testing.T) {
	var mu sync.Mutex
	var vistas []string
	creado := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		vistas = append(vistas, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/nueva/uno" && !creado:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no"}}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/wiki/pages"):
			_, _ = w.Write([]byte(`{"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/issue-imports"):
			_, _ = w.Write([]byte(`{"id":"abc","state":"checked"}`))
		case strings.Contains(r.URL.Path, "/issue-imports/abc"):
			_, _ = w.Write([]byte(`{"id":"abc","state":"done","issues":1,"assigned":1,"left":[]}`))
		case r.URL.Path == "/api/v1/orgs/nueva/projects/empty":
			creado = true
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	carpeta := t.TempDir()
	if err := os.WriteFile(filepath.Join(carpeta, "organizacion-acme-20300101-0000.json"), []byte(mudanzaJSONPrueba), 0o600); err != nil {
		t.Fatal(err)
	}
	zipUno := mudanzaZipPrueba(t, map[string]string{
		"codigo/main.go":    "package main\n",
		"wiki/paginas.json": `[{"direccion":"inicio","titulo":"Inicio","ruta":"wiki/inicio.md"},{"direccion":"guia","titulo":"Guia","ruta":"wiki/guia.md"}]`,
		"wiki/inicio.md":    "hola",
		"wiki/guia.md":      "ahora",
		"wiki/historial/guia.jsonl": `{"version":2,"autor":"ana","fecha":"2030-01-02T00:00:00Z","vigente":true,"con_texto":true,"texto":"ahora"}` + "\n" +
			`{"version":1,"autor":"beto","fecha":"2030-01-01T00:00:00Z","motivo":"alta","con_texto":true,"texto":"antes"}` + "\n",
		"indice.json": `{"propuestas":[{}],"wiki":[{}]}`,
	})
	if err := os.WriteFile(filepath.Join(carpeta, "proyecto-acme-uno.zip"), zipUno, 0o600); err != nil {
		t.Fatal(err)
	}
	cuentas := filepath.Join(carpeta, "cuentas.txt")
	if err := os.WriteFile(cuentas, []byte("# quién es quién\nana=ana.perez\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errs := correr(dir, "org", "importar", carpeta, "nueva", "--sin-codigo")
	if code != salidaBien || !strings.Contains(out, "nueva/uno: se crea, privado") || !strings.Contains(out, "No se cambió nada") {
		t.Errorf("plan: %d %q %s", code, out, errs)
	}
	for _, v := range vistas {
		if !strings.HasPrefix(v, "GET ") {
			t.Errorf("sin --si no se escribe: %s", v)
		}
	}

	vistas = nil
	code, out, errs = correr(dir, "org", "importar", carpeta, "nueva", "--sin-codigo", "--cuentas", cuentas, "--si")
	if code != salidaBien {
		t.Fatalf("aplicar: %d %q %s", code, out, errs)
	}
	for _, quiero := range []string{
		"PATCH /api/v1/orgs/nueva/profile ", "POST /api/v1/orgs/nueva/teams ", "PUT /api/v1/orgs/nueva/teams/nucleo/members/ana.perez ",
		`PATCH /api/v1/orgs/nueva/teams/nucleo {"review_assignment":{"method":"carga","count":2}}`,
		"POST /api/v1/orgs/nueva/projects/empty ", "POST /api/v1/projects/nueva/uno/wiki/pages ", "PATCH /api/v1/projects/nueva/uno/presentation ",
	} {
		if !slices.ContainsFunc(vistas, func(v string) bool { return strings.HasPrefix(v, quiero) }) {
			t.Errorf("falta %q en %q", quiero, vistas)
		}
	}
	historia := `POST /api/v1/projects/nueva/uno/wiki/import-page {"author":"ana","body":"ahora","note":"2030-01-02",` +
		`"older":[{"author":"beto","body":"antes","note":"2030-01-01 · alta","title":""}],"title":"Guia"}`
	if !slices.ContainsFunc(vistas, func(v string) bool { return strings.TrimSpace(v) == historia }) {
		t.Errorf("la historia de la wiki: %q", vistas)
	}
	for _, quiero := range []string{"beto", "era public", "webhooks (1)", "1 propuestas"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("a mano: falta %q en %q", quiero, out)
		}
	}

	// Ya existe: sin --completar no se toca.
	vistas = nil
	code, out, errs = correr(dir, "org", "importar", carpeta, "nueva", "--sin-codigo", "--si")
	if code != salidaBien || !strings.Contains(out, "no se toca") {
		t.Errorf("repetir: %d %q %s", code, out, errs)
	}
	if slices.ContainsFunc(vistas, func(v string) bool {
		return strings.Contains(v, "/projects/nueva/uno") && !strings.HasPrefix(v, "GET ")
	}) {
		t.Errorf("repetir tocó el proyecto: %q", vistas)
	}
}

func TestOrgImportarSinArchivo(t *testing.T) {
	if code, _, errs := correr(t.TempDir(), "org", "importar", t.TempDir(), "nueva"); code != salidaUso || !strings.Contains(errs, "org exportar") {
		t.Errorf("carpeta vacía: %d %s", code, errs)
	}
}

func TestMudanzaArbolNoSaleNiTocaGit(t *testing.T) {
	datos := mudanzaZipPrueba(t, map[string]string{
		"codigo/bien/a.txt":          "a",
		"codigo/.git/config":         "[core]",
		"codigo/sub/.GIT/hooks/x":    "#!/bin/sh",
		"codigo/.g\u200cit/config":   "[core]",
		"codigo/../fuera.txt":        "no",
		"codigo/git~1/config":        "[core]",
		"issues/manifest.json":       "{}",
		"codigo/.gitignore":          "a.txt",
		"codigo/bien/.gitattributes": "",
	})
	z, err := zip.NewReader(bytes.NewReader(datos), int64(len(datos)))
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	dir := filepath.Join(base, "repo")
	escritos, fuera, err := mudanzaArbol(z, "codigo/", dir)
	if err != nil || escritos != 3 || fuera != 5 {
		t.Fatalf("escritos %d, fuera %d, %v", escritos, fuera, err)
	}
	if _, err := os.Stat(filepath.Join(base, "fuera.txt")); err == nil {
		t.Error("se escribió fuera de la carpeta")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Error("se escribió una carpeta .git")
	}
}
