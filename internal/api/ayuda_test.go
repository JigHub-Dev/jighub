package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
)

// La ayuda se lee sin cuenta y sin base de datos: la da quien la monta.
func TestAyudaPorLaAPI(t *testing.T) {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com/"})
	get := func(path string) (int, map[string]any) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "198.51.100.9:1"
		rec := httptest.NewRecorder()
		a.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, _ := get("/api/v1/help"); code != http.StatusServiceUnavailable {
		t.Errorf("sin conectar: %d", code)
	}

	var asked []string
	a.SetHelp(api.HelpSource{
		Search: func(_ context.Context, q string) []api.HelpDoc {
			asked = append(asked, q)
			return []api.HelpDoc{{Page: "tokens", Title: "Tokens"}}
		},
		Page: func(_ context.Context, name string) (api.HelpDoc, bool) {
			return api.HelpDoc{Page: name, Body: "Texto\n"}, name == "tokens"
		},
	})

	code, out := get("/api/v1/help?q=+" + strings.Repeat("a", 200))
	if code != http.StatusOK || len(asked) != 1 || len(asked[0]) != 80 {
		t.Fatalf("búsqueda: %d %q", code, asked)
	}
	first := out["data"].([]any)[0].(map[string]any)
	if first["page"] != "tokens" || first["url"] != "https://hub.example.com/ayuda/tokens" {
		t.Errorf("resultado: %v", first)
	}
	if code, out := get("/api/v1/help/tokens"); code != http.StatusOK || out["body"] != "Texto\n" {
		t.Errorf("página: %d %v", code, out)
	}
	if code, _ := get("/api/v1/help/no-existe"); code != http.StatusNotFound {
		t.Errorf("página que no hay: %d", code)
	}
}
