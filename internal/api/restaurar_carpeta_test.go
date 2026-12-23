package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// Restaurar una carpeta: `dry_run` dice qué cambiaría sin escribir y confirmar manda un solo `land`.
func TestRestoreCarpetaAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		entry := func(name, kind string) map[string]any {
			return map[string]any{"name": name, "kind": kind, "size": 4, "mode": "100644", "hash": "abc", "last_tx": 2}
		}
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{jigd.CapLandFilesBase}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "cat":
			if args["inline"] == true { // al confirmar se lee lo de entonces
				return map[string]any{"kind": "file", "size": 4, "content": "uno\n", "encoding": "utf8", "eof": true}, ""
			}
			return nil, "NotFound" // una carpeta: se confirma con `tree`
		case "tree":
			switch args["path"] {
			case "docs":
				if args["tx"] == float64(3) {
					return map[string]any{"entries": []any{entry("guia.md", "file")}}, ""
				}
				return map[string]any{"entries": []any{entry("nueva.md", "file")}}, ""
			case nil, "":
				return map[string]any{"entries": []any{entry("docs", "dir")}}, ""
			}
			return nil, "NotFound"
		case "diff":
			return map[string]any{"files": []any{
				map[string]any{"path": "docs/guia.md", "op": "delete"},
				map[string]any{"path": "docs/nueva.md", "op": "add"},
			}}, ""
		case "land":
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
	f.a.SetTools(api.Tools{JD: jd})
	const url = "/api/v1/projects/acme/cerrado/restore"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)

	code, o, _ := f.send("POST", url, tok, `{"path":"docs","tx":3,"dry_run":true}`)
	if code != http.StatusOK || o["dry_run"] != true || len(o["changes"].([]any)) != 2 {
		t.Fatalf("vista previa: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("la vista previa no escribe: %v", sent)
	}
	if code, o, _ := f.send("POST", url, tok, `{"path":"docs","tx":3}`); code != http.StatusCreated || o["tx"] != float64(6) {
		t.Fatalf("restaurar: %d %v", code, o)
	}
	if len(sent) != 1 || len(sent[0]["files"].([]any)) != 2 {
		t.Fatalf("un solo land con los dos archivos: %v", sent)
	}
	if sent[0]["motive"] != "Restaurar docs como estaba en @3" {
		t.Errorf("motivo: %v", sent[0]["motive"])
	}
}
