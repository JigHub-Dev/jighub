package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
)

// Pedir como archivo un enlace dice adónde apunta; pedir una carpeta dice que lo es y con qué listarla.
func TestArchivoQueNoEsArchivo(t *testing.T) {
	f := setup(t)
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch {
		case op == "cat" && args["path"] == "enlace":
			return map[string]any{"kind": "symlink", "target": "README.md", "path": "enlace", "tx": 3, "size": 9, "content": "README.md", "encoding": "utf8", "eof": true}, ""
		case op == "cat":
			return nil, "Unsupported"
		case op == "tree":
			return map[string]any{"tx": 3, "path": "src", "entries": []any{}}, ""
		}
		return nil, "InvalidArgument"
	})
	f.a.SetTools(api.Tools{JD: jd})
	base := "/api/v1/projects/acme/abierto/file?path="
	code, obj, _, _ := f.get(base+"enlace", "")
	if code != 200 || obj["target"] != "README.md" || obj["kind"] != "symlink" || obj["content"] != "" {
		t.Fatalf("enlace: %d %v", code, obj)
	}
	code, obj, _, _ = f.get(base+"src", "")
	if code != 422 || errCode(obj) != "unsupported" || !strings.Contains(obj["error"].(map[string]any)["message"].(string), "es una carpeta") {
		t.Fatalf("carpeta: %d %v", code, obj)
	}
}

// Listar un archivo dice que se lee; pedir un @N que no llegó dice por dónde va el tronco.
func TestRutaOCambioEquivocado(t *testing.T) {
	f := setup(t)
	jd := fakeJigd(t, func(op string, _ map[string]any) (any, string) {
		switch op {
		case "tree":
			return nil, "InvalidArgument"
		case "cat":
			return map[string]any{"kind": "file", "path": "go.mod", "tx": 3}, ""
		case "folders":
			return map[string]any{"tip": 3}, ""
		case "diff":
			return nil, "NotFound"
		}
		return nil, "InvalidArgument"
	})
	f.a.SetTools(api.Tools{JD: jd})
	msg := func(obj map[string]any) string { s, _ := obj["error"].(map[string]any)["message"].(string); return s }
	code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/tree?path=go.mod", "")
	if code != 422 || !strings.Contains(msg(obj), "es un archivo") {
		t.Fatalf("listar un archivo: %d %v", code, obj)
	}
	code, obj, _, _ = f.get("/api/v1/projects/acme/abierto/changes/99/diff", "")
	if code != 404 || !strings.Contains(msg(obj), "va por @3") {
		t.Fatalf("un @N que no llegó: %d %v", code, obj)
	}
}

// Un archivo con bytes 0 es binario aunque sea UTF-8 válido.
func TestArchivoConCerosEsBinario(t *testing.T) {
	f := setup(t)
	jd := fakeJigd(t, func(op string, _ map[string]any) (any, string) {
		if op != "cat" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"content": "a\x00b\x00", "encoding": "utf8", "eof": true, "size": 4, "kind": "file", "tx": 3, "path": "u.txt"}, ""
	})
	f.a.SetTools(api.Tools{JD: jd})
	code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/file?path=u.txt", "")
	if code != 200 || obj["encoding"] != "base64" {
		t.Fatalf("con ceros: %d %v", code, obj)
	}
}
