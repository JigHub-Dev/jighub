package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// El tráfico es de quien puede cambiar los ajustes. A los demás se les responde como ante un proyecto que no existe, también en
// uno público que sí pueden leer.
func TestTraficoSoloQuienAdministra(t *testing.T) {
	f := setup(t)
	manda := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	lee := f.token(t, f.ana, f.ana, authz.ProjectRead)
	otro := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)

	code, got, _, _ := f.get("/api/v1/projects/acme/cerrado/traffic", manda)
	if code != 200 {
		t.Fatalf("quien mantiene: %d %v", code, got)
	}
	if days, _ := got["days"].([]any); len(days) != 14 || got["views"] != float64(0) {
		t.Errorf("sin visitas: %v", got)
	}

	for nombre, caso := range map[string]struct{ path, token string }{
		"token sin el permiso":  {"/api/v1/projects/acme/cerrado/traffic", lee},
		"sin el rol":            {"/api/v1/projects/acme/abierto/traffic", otro},
		"anónimo en un público": {"/api/v1/projects/acme/abierto/traffic", ""},
		"anónimo en un privado": {"/api/v1/projects/acme/cerrado/traffic", ""},
		"no existe":             {"/api/v1/projects/acme/nada/traffic", manda},
	} {
		if code, got, _, _ := f.get(caso.path, caso.token); code != 404 || errCode(got) != "not_found" {
			t.Errorf("%s: %d %v", nombre, code, got)
		}
	}
}
