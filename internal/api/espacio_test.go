package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/store"
)

type tallas struct{}

func (tallas) Breakdown(context.Context, store.Project) (espacio.Breakdown, error) {
	return espacio.Breakdown{Total: 7, Parts: []espacio.Part{{Key: espacio.PartCode, Name: "Código e historial", Bytes: 7}}}, nil
}

// El desglose es de quien administra: ni el token sin project.settings, ni quien no llega al proyecto, ni un anónimo.
func TestEspacioDeUnProyecto(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{Sizes: tallas{}})
	const path = "/api/v1/projects/acme/cerrado/space"
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	code, obj, _, _ := f.get(path, admin)
	if code != 200 || obj["total_bytes"] != float64(7) || len(obj["parts"].([]any)) != 1 {
		t.Fatalf("quien administra: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.ProjectRead)); code != 403 {
		t.Fatalf("token sin project.settings: %d", code)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)); code != 404 {
		t.Fatalf("sin acceso al proyecto: %d", code)
	}
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Fatalf("anónimo: %d", code)
	}
}
