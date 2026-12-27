package textos

import (
	"testing"

	"jighub/internal/idioma"
)

// El resumen de las versiones de una migración se guarda en español y se pinta entero en inglés.
func TestElResumenDeLasVersionesMigradasSeTraduceEntero(t *testing.T) {
	ctx := idioma.Con(t.Context(), "en")
	got := EntregaEGuardado(ctx, "107 adjuntos, 1 suma .sha256 que jighub ya calcula, 2 adjuntos sin traer (mira las notas); 7 etiquetas sin versión como marcadores")
	want := "107 attachments, 1 .sha256 sum jighub already computes, 2 attachments left out (see the notes); 7 tags without a release as markers"
	if got != want {
		t.Errorf("%q", got)
	}
}
