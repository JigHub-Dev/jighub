package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// Mover una carpeta: `dry_run` dice qué tocaría sin escribir y confirmar manda un solo `land` con borrados y altas.
func TestMoverCarpetaAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{jigd.CapLandFilesBase}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "tree":
			switch args["path"] {
			case "docs":
				return map[string]any{"entries": []any{map[string]any{"name": "guia.md", "kind": "file", "size": 4, "mode": "100644", "hash": "abc", "last_tx": 2}}}, ""
			case nil, "":
				return map[string]any{"entries": []any{map[string]any{"name": "docs", "kind": "dir", "files": 1, "last_tx": 2}}}, ""
			}
			return nil, "NotFound"
		case "cat":
			return map[string]any{"path": "docs/guia.md", "kind": "file", "size": 4, "content": "hola", "encoding": "utf8", "offset": 0, "eof": true, "total": 4, "tx": 5}, ""
		case "land":
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
	f.a.SetTools(api.Tools{JD: jd})
	const url = "/api/v1/projects/acme/cerrado/move"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)

	code, o, _ := f.send("POST", url, tok, `{"path":"docs","to":"manual","dry_run":true}`)
	if code != http.StatusOK || o["dry_run"] != true || len(o["changes"].([]any)) != 1 {
		t.Fatalf("vista previa: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("la vista previa no escribe: %v", sent)
	}
	if code, o, _ := f.send("POST", url, tok, `{"path":"docs"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("sin to ni delete no hace nada: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", url, tok, `{"path":"docs","to":"manual"}`); code != http.StatusCreated || o["tx"] != float64(6) {
		t.Fatalf("mover: %d %v", code, o)
	}
	if len(sent) != 1 || len(sent[0]["files"].([]any)) != 2 || sent[0]["motive"] != "Renombrar docs a manual" {
		t.Fatalf("un solo land con el borrado y el alta: %v", sent)
	}
	lee := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", url, lee, `{"path":"docs","delete":true}`); code != http.StatusForbidden {
		t.Errorf("leer no basta: %d %v", code, o)
	}
}
