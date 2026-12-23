package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/api"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// El documento dice en cada escritura qué cabecera de la puerta común le vale.
func TestOpenAPIDiceLasCabecerasDeEscritura(t *testing.T) {
	f := setup(t)
	// Sin montar, una ruta no sale en el documento y los casos «false» pasarían sin mirar nada.
	f.withTools(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, c, l), Conv: c, Labels: l})
	f.a.SetIssueImages(api.IssueImageTools{})
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil))
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ Name, In string } `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	has := func(path, method, name string) bool {
		for _, p := range doc.Paths[path][method].Parameters {
			if p.In == "header" && p.Name == name {
				return true
			}
		}
		return false
	}
	const issues = "/api/v1/projects/{org}/{project}/issues"
	for _, c := range []struct {
		path, method, name string
		want               bool
	}{
		{issues, "post", "Idempotency-Key", true},
		{"/api/v1/projects/{org}/{project}/commits", "post", "Idempotency-Key", true},
		{"/api/v1/projects/{org}/{project}/issue-images", "post", "Idempotency-Key", false},
		{issues + "/{number}", "patch", "If-Match", true},
		{issues, "get", "If-Match", false},
	} {
		if _, ok := doc.Paths[c.path][c.method]; !ok {
			t.Errorf("%s %s no está en el documento", c.method, c.path)
		}
		if got := has(c.path, c.method, c.name); got != c.want {
			t.Errorf("%s %s %s: %v", c.method, c.path, c.name, got)
		}
	}
}
