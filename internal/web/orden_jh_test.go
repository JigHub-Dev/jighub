package web

import (
	"testing"

	"jighub/internal/store"
)

// El botón copia la orden de jh que lee lo mismo que enseña la página.
func TestOrdenDeJhDeUnCambioYDeUnaPropuesta(t *testing.T) {
	ref := &ProjectRef{Org: store.Organization{Slug: "acme"}, Project: store.Project{Slug: "api"}}
	for got, want := range map[string]string{
		ordenDeCambio(ref, 12, "resumen"):                 "jh cambio ver acme/api @12",
		ordenDeCambio(ref, 12, "archivos"):                "jh cambio ver acme/api @12 --diff",
		ordenDePropuesta(ref, 3, "resumen"):               "jh propuesta ver acme/api 3",
		ordenDePropuesta(ref, 3, "archivos"):              "jh propuesta diff acme/api 3",
		ordenDe("issue ver", ref.Base(), "7"):             "jh issue ver acme/api 7",
		ordenDeComparacion(ref.Base(), "v1", 9, 3, "src"): "jh comparar acme/api @3 @9 --ruta src --diff --tronco v1",
	} {
		if got != want {
			t.Errorf("%q, se esperaba %q", got, want)
		}
	}
}
