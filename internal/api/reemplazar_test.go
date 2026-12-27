package api_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// replaceJig es commitJig con el contenido de sus archivos.
func replaceJig(t *testing.T, sent *[]map[string]any) *jigd.Client {
	content := map[string]string{"README.md": "# Hola mundo\n", "docs/guia.md": "mundo\r\nMundo\r\n", "main.go": "package main\n"}
	return fakeJigd(t, func(op string, args map[string]any) (any, string) {
		path, _ := args["path"].(string)
		switch op {
		case "tree_files": // un jig que no la conoce: se piden las carpetas una a una
			return jigDetails{"reason": jigd.ReasonUnknownOp}, "InvalidArgument"
		case "ping":
			return map[string]any{"capabilities": []string{"land_files_base"}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "tree":
			file := func(path, name string, last int) map[string]any {
				return map[string]any{"name": name, "path": path, "kind": "file", "size": len(content[path]), "mode": "100644", "hash": "h-" + name, "last_tx": last}
			}
			entries := []any{file("docs/guia.md", "guia.md", 5)}
			if path == "" {
				entries = []any{file("README.md", "README.md", 2), file("main.go", "main.go", 1),
					map[string]any{"name": "docs", "path": "docs", "kind": "dir", "files": 1, "last_tx": 5}}
			}
			tx := args["tx"]
			if tx == nil {
				tx = 5
			}
			return map[string]any{"tx": tx, "path": path, "entries": entries}, ""
		case "cat":
			c, found := content[path]
			if !found {
				return nil, "NotFound"
			}
			return map[string]any{"path": path, "kind": "file", "size": len(c), "content": c, "encoding": "utf8", "offset": 0, "eof": true, "total": len(c), "tx": 5}, ""
		case "land":
			*sent = append(*sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
}

func TestReplaceAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: replaceJig(t, &sent)})
	const url = "/api/v1/projects/acme/cerrado/replace"
	const body = `{"base_tx":5,"find":"mundo","with":"planeta"}`

	if code, _, _ := f.send("POST", url, "", body); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", url, reader, body); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura aplicando: %d %v", code, o)
	}
	if code, o, _, _ := f.get(url+"?find=mundo&with=planeta", reader); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura mirando: %d %v", code, o)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)

	code, o, _, _ := f.get(url+"?find=mundo&with=planeta", tok)
	if code != 200 || o["base_tx"] != float64(5) || o["matches"] != float64(2) || len(o["files"].([]any)) != 2 || o["as_proposal"] != false {
		t.Fatalf("vista previa: %d %v", code, o)
	}
	code, o, _, _ = f.get(url+"?find=mundo&with=planeta&ignore_case=true&path=docs/", tok)
	if code != 200 || o["matches"] != float64(2) || len(o["files"].([]any)) != 1 {
		t.Fatalf("vista previa sin mayúsculas y con ruta: %d %v", code, o)
	}
	for _, c := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"sin base", `{"find":"mundo","with":"x"}`, 422, "base_required"},
		{"sin find", `{"base_tx":5,"find":"","with":"x"}`, 422, "invalid"},
		{"dos líneas", `{"base_tx":5,"find":"a\nb","with":"x"}`, 422, "invalid"},
		{"no cambia nada", `{"base_tx":5,"find":"a","with":"a"}`, 422, "invalid"},
		{"nada que reemplazar", `{"base_tx":5,"find":"no-está","with":"x"}`, 422, "nothing_to_change"},
		{"elegido sin coincidencias", `{"base_tx":5,"find":"mundo","with":"x","files":["README.md","main.go"]}`, 422, "invalid_paths"},
		{"cambió después", `{"base_tx":4,"find":"mundo","with":"x"}`, 409, "conflict"},
		{"base del futuro", `{"base_tx":9,"find":"mundo","with":"x"}`, 404, "not_found"},
	} {
		if code, o, _ := f.send("POST", url, tok, c.body); code != c.status || errCode(o) != c.code {
			t.Errorf("%s: %d %v", c.name, code, o)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("nada de lo anterior debía escribir: %v", sent)
	}

	code, o, _ = f.send("POST", url, tok, body)
	if code != 201 || o["tx"] != float64(6) || o["files"] != float64(2) {
		t.Fatalf("aplicar: %d %v", code, o)
	}
	if len(sent) != 1 || sent[0]["base"] != "@5" || sent[0]["if_unchanged_since"] != "@5" || sent[0]["motive"] != "Reemplazar «mundo» por «planeta»" ||
		!strings.Contains(sent[0]["notes"].(string), "2 coincidencias en 2 archivos") {
		t.Fatalf("lo mandado a jig: %v", sent)
	}
}
