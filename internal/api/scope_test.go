package api_test

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/api"
)

// Toda ruta registrada de la API es de una organización (lleva {org} en la dirección) o está declarada como de mantenimiento
// (crossOrg). Una ruta nueva sin clasificar no vería nada en modo cloud: esta prueba la delata.
func TestRutasDeLaAPIEstanClasificadas(t *testing.T) {
	a := api.New(api.Deps{})
	a.SetTools(api.Tools{}) // registra el resto de rutas (código, issues, tableros, webhooks…)
	param := regexp.MustCompile(`\{[^}]+\}`)
	for _, pattern := range a.Routes() {
		method, path, _ := strings.Cut(pattern, " ")
		sample := param.ReplaceAllStringFunc(path, func(p string) string {
			if p == "{org}" {
				return "acme"
			}
			return "x"
		})
		kind, slug, why := a.Scope(httptest.NewRequest(method, sample, nil))
		switch {
		case strings.Contains(path, "{org}") && !strings.HasPrefix(path, "/api/v1/instance/"): // las de quien administra cruzan organizaciones
			if kind != api.ScopePinned || slug != "acme" {
				t.Errorf("%s lleva {org} y debía fijar la organización: kind=%v slug=%q", pattern, kind, slug)
			}
		case kind != api.ScopeMaintenance || why == "":
			t.Errorf("%s no lleva {org} y no está en crossOrg (api/scope.go): sin clasificar, no vería nada en modo cloud", pattern)
		}
	}
}

func TestPinnedOrg(t *testing.T) {
	cases := []struct {
		path, slug string
		ok         bool
	}{
		{"/api/v1/orgs/acme", "acme", true},
		{"/api/v1/orgs/acme/members", "acme", true},
		{"/api/v1/orgs/acme/boards/3/items", "acme", true},
		{"/api/v1/projects/acme/abierto", "acme", true},
		{"/api/v1/projects/acme/abierto/changes/1/checks", "acme", true},
		{"/api/v1/orgs", "", false},
		{"/api/v1/projects", "", false},
		{"/api/v1/user", "", false},
		{"/api/v1/issues", "", false},
		{"/api/", "", false},
		{"/acme/abierto", "", false},
	}
	for _, c := range cases {
		slug, ok := api.PinnedOrg(c.path)
		if slug != c.slug || ok != c.ok {
			t.Errorf("PinnedOrg(%q) = %q, %v; quiero %q, %v", c.path, slug, ok, c.slug, c.ok)
		}
	}
}
