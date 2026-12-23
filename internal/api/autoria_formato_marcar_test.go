package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// PUT …/changes/{tx}/format-only entra la lista como un envío más; quitar lo que no está no escribe nada.
func TestFormatOnlyAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{jigd.CapLandFilesBase}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "cat":
			return nil, "NotFound" // todavía no hay lista
		case "tree":
			return map[string]any{"entries": []any{}}, ""
		case "land":
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})
	f.a.SetTools(api.Tools{JD: jd})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	const url = "/api/v1/projects/acme/cerrado/changes/"

	if code, o, _ := f.send("DELETE", url+"2/format-only", tok, ""); code != http.StatusConflict || len(sent) != 0 {
		t.Fatalf("quitar lo que no está: %d %v %v", code, o, sent)
	}
	if code, o, _ := f.send("PUT", url+"9/format-only", tok, ""); code != http.StatusNotFound || len(sent) != 0 {
		t.Fatalf("un @N que no existe: %d %v %v", code, o, sent)
	}
	if code, o, _ := f.send("PUT", url+"2/format-only", tok, ""); code != http.StatusCreated || o["tx"] != float64(6) {
		t.Fatalf("apuntar: %d %v", code, o)
	}
	if len(sent) != 1 || sent[0]["motive"] != "Marcar @2 como cambio de solo formato" {
		t.Errorf("land: %v", sent)
	}
}
