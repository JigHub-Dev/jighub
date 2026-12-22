package terminal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// carpetaFalsa es un jig que contesta `status` y `diff --stat` con lo que se le diga, sobre una carpeta de verdad.
type carpetaFalsa struct {
	dir, proyecto, tronco, choques, archivos string
}

func (c carpetaFalsa) jig(_ context.Context, _ string, args ...string) ([]byte, error) {
	if args[0] == "status" {
		ruta, _ := json.Marshal(c.dir)
		return []byte(`{"ok":true,"result":{"path":` + string(ruta) + `,"project":"` + c.proyecto + `","trunk_name":"` + c.tronco + `","conflicts":[` + c.choques + `]}}`), nil
	}
	return []byte(`{"ok":true,"result":{"label":{"kind":"draft","base_tx":41},"files":[` + c.archivos + `]}}`), nil
}

func proponerDesde(t *testing.T, c carpetaFalsa, args ...string) (int, string, []byte) {
	t.Helper()
	var subido []byte
	var envios atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"jig_project":"demo"}`)
			return
		}
		envios.Add(1)
		subido, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":7,"version":1,"url":"https://ejemplo/7"}`)
	}))
	t.Cleanup(srv.Close)
	cfg := conSesion(t, srv.URL)
	var out, errb bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(""), EntradaEsTerminal: true, Salida: &out, Errores: &errb,
		Var: func(k string) string {
			if k == variableConfig {
				return cfg
			}
			return ""
		}, Maquina: "prueba", Sistema: "prueba", Jig: c.jig})
	if code != salidaBien && envios.Load() != 0 {
		t.Fatalf("falló y aun así subió: %s", subido)
	}
	return code, errb.String(), subido
}

var abrirDesde = []string{"propuesta", "abrir", "equipo/demo", "--titulo", "T", "--carpeta", "."}

func escribir(t *testing.T, ruta string, b []byte, modo os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(ruta), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ruta, b, modo); err != nil {
		t.Fatal(err)
	}
}

func TestProponerDesdeLaCarpeta(t *testing.T) {
	dir := t.TempDir()
	escribir(t, filepath.Join(dir, "a.txt"), []byte("uno\n"), 0o644)
	escribir(t, filepath.Join(dir, "bin", "x.sh"), []byte("echo\n"), 0o755)
	escribir(t, filepath.Join(dir, "foto.bin"), []byte{0, 1, 2}, 0o644)
	c := carpetaFalsa{dir: dir, proyecto: "demo", tronco: "principal", archivos: `{"path":"a.txt","op":"modify"},{"path":"bin/x.sh","op":"add"},{"path":"foto.bin","op":"rename","from":"vieja.bin"},{"path":"adios.txt","op":"delete"}`}
	code, avisos, cuerpo := proponerDesde(t, c, abrirDesde...)
	if code != salidaBien {
		t.Fatalf("salida %d: %s", code, avisos)
	}
	var in struct {
		BaseTx uint64          `json:"base_tx"`
		Files  []archivoSubido `json:"files"`
		Patch  string          `json:"patch"`
	}
	if err := json.Unmarshal(cuerpo, &in); err != nil {
		t.Fatal(err)
	}
	want := []archivoSubido{
		{Path: "a.txt", Content: "uno\n"},
		{Path: "bin/x.sh", Content: "echo\n", Executable: true},
		{Path: "vieja.bin", Delete: true},
		{Path: "foto.bin", ContentBase64: base64.StdEncoding.EncodeToString([]byte{0, 1, 2})},
		{Path: "adios.txt", Delete: true},
	}
	if in.BaseTx != 41 || in.Patch != "" || len(in.Files) != len(want) {
		t.Fatalf("subió %s", cuerpo)
	}
	for i := range want {
		if in.Files[i] != want[i] {
			t.Errorf("archivo %d: %+v, se esperaba %+v", i, in.Files[i], want[i])
		}
	}
	for _, linea := range []string{"sube a.txt", "borra adios.txt"} {
		if !strings.Contains(avisos, linea) {
			t.Errorf("no dijo «%s»: %s", linea, avisos)
		}
	}
}

func TestLaCarpetaQueNoSeSube(t *testing.T) {
	dir := t.TempDir()
	escribir(t, filepath.Join(dir, "a.txt"), []byte("uno\n"), 0o644)
	fuera := t.TempDir()
	escribir(t, filepath.Join(fuera, "secreto"), []byte("no\n"), 0o600)
	if err := os.Symlink(filepath.Join(fuera, "secreto"), filepath.Join(dir, "enlace")); err != nil {
		t.Skip("sin enlaces simbólicos")
	}
	if err := os.Symlink(fuera, filepath.Join(dir, "sale")); err != nil {
		t.Fatal(err)
	}
	bien := carpetaFalsa{dir: dir, proyecto: "demo", tronco: "principal", archivos: `{"path":"a.txt","op":"modify"}`}
	casos := map[string]func(c *carpetaFalsa){
		"otro proyecto":             func(c *carpetaFalsa) { c.proyecto = "otro" },
		"otro tronco":               func(c *carpetaFalsa) { c.tronco = "v2" },
		"choques":                   func(c *carpetaFalsa) { c.choques = `{"path":"a.txt"}` },
		"sin cambios":               func(c *carpetaFalsa) { c.archivos = "" },
		"un enlace":                 func(c *carpetaFalsa) { c.archivos = `{"path":"enlace","op":"add"}` },
		"por un enlace hacia fuera": func(c *carpetaFalsa) { c.archivos = `{"path":"sale/secreto","op":"add"}` },
		"ruta que sube":             func(c *carpetaFalsa) { c.archivos = `{"path":"../secreto","op":"add"}` },
	}
	for nombre, cambiar := range casos {
		c := bien
		cambiar(&c)
		code, avisos, cuerpo := proponerDesde(t, c, abrirDesde...)
		if code == salidaBien || cuerpo != nil {
			t.Errorf("%s: subió %s (%s)", nombre, cuerpo, avisos)
		}
	}
	code, _, _ := proponerDesde(t, bien, append(abrirDesde[:len(abrirDesde):len(abrirDesde)], "--base", "@3")...)
	if code != salidaUso {
		t.Errorf("--carpeta con --base: salida %d", code)
	}
}
