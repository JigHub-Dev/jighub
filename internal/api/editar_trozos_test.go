package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// `edits` cambia trozos de un archivo: el servidor lo lee en la base, aplica y manda el contenido entero en un solo `land`. Si el
// texto no está o está repetido, no escribe nada.
func TestEscribirConEdits(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{jigd.CapLandFilesBase}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "tree":
			return map[string]any{"entries": []any{map[string]any{"name": "a.txt", "kind": "file", "size": 12, "mode": "100644", "hash": "abc", "last_tx": 2}}}, ""
		case "cat":
			const content = "uno\r\ndos\r\ndos\r\nxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\r\n"
			return map[string]any{"path": "a.txt", "kind": "file", "size": len(content), "content": content, "encoding": "utf8", "offset": 0, "eof": true, "total": len(content), "tx": 5}, ""
		case "land":
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
	f.a.SetTools(api.Tools{JD: jd})
	const url = "/api/v1/projects/acme/cerrado/commits"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)

	for body, want := range map[string]string{
		`{"motive":"m","files":[{"path":"a.txt","edits":[{"old":"tres","new":"x"}]}]}`:                          "edit_no_match",
		`{"motive":"m","files":[{"path":"a.txt","edits":[{"old":"dos","new":"x"}]}]}`:                           "edit_ambiguous",
		`{"motive":"m","files":[{"path":"a.txt","content":"x","edits":[{"old":"uno","new":"x"}]}],"base_tx":5}`: "invalid",
		`{"motive":"m","files":[{"path":"a.txt","edits":[{"old":"uno","new":"x"}]},{"path":"b","content":""}]}`: "invalid",
	} {
		if code, o, _ := f.send("POST", url, tok, body); code != http.StatusUnprocessableEntity || errCode(o) != want {
			t.Errorf("%s: %d %v", body, code, o)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("nada se escribió: %v", sent)
	}
	code, o, _ := f.send("POST", url, tok, `{"motive":"cambia","files":[{"path":"a.txt","edits":[{"old":"uno\n","new":"1\n"},{"old":"dos","new":"2","all":true}]}]}`)
	if code != http.StatusCreated || o["tx"] != float64(6) || o["base_tx"] != float64(5) {
		t.Fatalf("editar: %d %v", code, o)
	}
	if len(sent) != 1 || sent[0]["base"] != "@5" || sent[0]["files"].([]any)[0].(map[string]any)["content"] != "1\r\n2\r\n2\r\nxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\r\n" {
		t.Fatalf("un land con el archivo cambiado: %v", sent)
	}
}
