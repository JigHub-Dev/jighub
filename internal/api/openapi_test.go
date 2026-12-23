package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
)

func TestOpenAPIIsConsistent(t *testing.T) {
	// Sin base de datos: registrar rutas no la toca, y la especificación sale de las estructuras.
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "test"})
	a.SetIssues(api.IssueTools{})
	a.SetTools(api.Tools{})
	a.SetProposals(api.ProposalTools{})
	a.SetForks(api.ForkTools{})
	a.SetProjectExports(api.ProjectExportTools{})
	a.SetReleases(api.ReleaseTools{})
	a.SetPackages(api.PackageTools{})
	a.SetBoards(api.BoardTools{})
	a.SetAutomations(api.AutomationTools{})
	a.SetChecks(api.CheckTools{})
	a.SetSecrets(nil)
	a.SetCommunity(api.CommunityTools{})
	a.SetWiki(api.WikiTools{})
	a.SetDeployments(api.DeploymentTools{})
	a.SetSites(api.SiteTools{})
	a.SetIssueFiles(api.IssueFileTools{})
	a.SetIssueImages(api.IssueImageTools{})
	a.SetDesign(nil)
	f := struct{ a *api.API }{a}

	req := httptest.NewRequest("GET", "/api/v1/openapi.json", nil)
	req.RemoteAddr = "198.51.100.8:1"
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	h := rec.Header()
	var doc map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &doc)
	if rec.Code != 200 || doc["openapi"] != "3.1.0" || h.Get("ETag") == "" || doc["info"].(map[string]any)["version"] != "test" {
		t.Fatalf("openapi.json: %d %v", rec.Code, h)
	}
	raw, _ := json.Marshal(doc)

	// Todo $ref apunta a un componente que existe.
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				name := strings.TrimPrefix(ref, "#/components/schemas/")
				if _, found := schemas[name]; !found {
					t.Errorf("$ref roto: %s", ref)
				}
			}
			for _, c := range x {
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(doc)

	// Cada ruta registrada está en la especificación, y cada operación declara sus parámetros de ruta y sus respuestas.
	paths := doc["paths"].(map[string]any)
	ids := map[string]bool{}
	for _, route := range f.a.Routes() {
		method, path, _ := strings.Cut(route, " ")
		item, ok := paths[path].(map[string]any)
		if !ok {
			t.Errorf("la ruta %s no está en la especificación", route)
			continue
		}
		op, ok := item[strings.ToLower(method)].(map[string]any)
		if !ok {
			t.Errorf("falta %s", route)
			continue
		}
		id := op["operationId"].(string)
		if ids[id] {
			t.Errorf("operationId repetido: %s", id)
		}
		ids[id] = true
		if op["summary"] == nil || op["responses"] == nil || op["tags"] == nil {
			t.Errorf("%s sin resumen, etiqueta o respuestas", route)
		}
		declared := map[string]bool{}
		if ps, ok := op["parameters"].([]any); ok {
			for _, p := range ps {
				declared[p.(map[string]any)["name"].(string)] = true
			}
		}
		for _, seg := range strings.Split(path, "/") {
			if strings.HasPrefix(seg, "{") && !declared[strings.Trim(seg, "{}")] {
				t.Errorf("%s no declara el parámetro %s", route, seg)
			}
		}
		if strings.Contains(op["summary"].(string), "/api/v1") {
			t.Logf("sin documentar: %s", route)
		}
	}

	// Lo documentado existe como ruta: no queda documentación de rutas que ya no están.
	registered := map[string]bool{}
	for _, r := range f.a.Routes() {
		registered[r] = true
	}
	for _, d := range api.DocumentedPatterns() {
		if !registered[d] && d != "GET /api/v1/openapi.json" {
			t.Errorf("documentada pero no registrada: %s", d)
		}
	}
	for _, want := range []string{"Page", "Error", "Change", "Webhook", "Issue"} {
		found := false
		for n := range schemas {
			if strings.Contains(n, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("falta un esquema %s", want)
		}
	}
	if !strings.Contains(string(raw), `"x-required-permission":"project.settings"`) {
		t.Error("las operaciones declaran el permiso del token")
	}
}
