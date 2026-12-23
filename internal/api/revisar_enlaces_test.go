package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/codesearch/fakejigd"
)

func TestRevisarEnlacesDelRepositorio(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "a", Motive: "m", Files: map[string]string{
		"README.md": "[bien](main.go)\n[roto](docs/nada.md)\n",
		"main.go":   "package main\n",
	}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/acme/abierto/link-check", nil)
	req.Header.Set("Authorization", "Bearer "+f.token(t, f.ana, f.ana, "project.read"))
	res := httptest.NewRecorder()
	f.h.ServeHTTP(res, req)
	body := res.Body.String()
	if res.Code != http.StatusOK || !strings.Contains(body, `"target":"docs/nada.md"`) || !strings.Contains(body, `"line":2`) || strings.Contains(body, `"target":"main.go"`) {
		t.Fatal(res.Code, body)
	}
}
