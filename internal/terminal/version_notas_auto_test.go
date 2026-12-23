package terminal

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionCrearConNotasGeneradasYSubirVarios(t *testing.T) {
	var creada, pedida string
	var subidos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/generate-notes"):
			pedida = string(cuerpo)
			_, _ = io.WriteString(w, `{"notes":"- un arreglo","tx":7}`)
		case strings.HasSuffix(r.URL.Path, "/releases"):
			creada = string(cuerpo)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"tag":"v2","state":"draft"}`)
		default:
			subidos = append(subidos, r.URL.Path)
			suma := sha256.Sum256(cuerpo)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"name":"x","sha256":"`+hex.EncodeToString(suma[:])+`"}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, _, errs := correr(dir, "version", "crear", "o/p", "v2", "--notas", "Hola.", "--generar-notas", "--desde", "v1"); code != 0 {
		t.Fatalf("crear: %d %s", code, errs)
	}
	if !strings.Contains(pedida, `"previous_tag":"v1"`) || !strings.Contains(creada, `"notes":"Hola.\n\n- un arreglo"`) || !strings.Contains(creada, `"tx":7`) {
		t.Fatalf("pedida %s, creada %s", pedida, creada)
	}
	if code, _, _ := correr(dir, "version", "crear", "o/p", "v2", "--desde", "v1"); code != salidaUso {
		t.Fatal("--desde solo va con --generar-notas")
	}

	carpeta := t.TempDir()
	a, b := filepath.Join(carpeta, "a.bin"), filepath.Join(carpeta, "b.bin")
	for _, f := range []string{a, b} {
		if err := os.WriteFile(f, []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, errs := correr(dir, "version", "subir", "o/p", "v2", a, filepath.Join(carpeta, "no-esta")); code != salidaUso || len(subidos) != 0 {
		t.Fatalf("si falta uno no sube ninguno: %d %s %v", code, errs, subidos)
	}
	if code, _, errs := correr(dir, "version", "subir", "o/p", "v2", a, b); code != 0 || len(subidos) != 2 {
		t.Fatalf("subir dos: %d %s %v", code, errs, subidos)
	}
}
