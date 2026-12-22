package api_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/labels"
)

// Un mantenedor de un proyecto no toca las etiquetas de la organización: valen para proyectos que puede no ver.
func TestEtiquetaHeredadaNoSeCambiaDesdeUnProyecto(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	base := "/api/v1/projects/acme/cerrado"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if err := labels.New(f.q, conv.New(f.pool, f.q)).SeedOrg(context.Background(), f.org.ID); err != nil {
		t.Fatal(err)
	}
	org, err := f.q.ListOrgLabels(context.Background(), f.org.ID)
	if err != nil || len(org) == 0 {
		t.Fatalf("la organización debe tener etiquetas: %v", err)
	}
	for _, m := range []string{"PATCH", "DELETE"} {
		if code, obj, _ := f.send(m, base+"/labels/"+url.PathEscape(org[0].Name), tok, `{"color":"000000"}`); code != 403 {
			t.Errorf("%s de una heredada: %d %v", m, code, obj)
		}
	}
}
