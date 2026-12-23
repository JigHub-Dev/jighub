package proposals

import (
	"testing"

	"jighub/internal/campoerr"
)

// Una regla de etiquetas que no se entiende dice su campo y sigue siendo un error de usuario.
func TestElNoDeUnasReglasDeEtiquetasDiceElCampo(t *testing.T) {
	_, err := parseLabelRules("sin igual")
	if d, ok := campoerr.De(err); !ok || d.Field != "label_rules" || !IsUserError(err) {
		t.Errorf("%+v %v %v", d, ok, err)
	}
}
