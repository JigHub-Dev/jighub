package releases_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// «1.0.0» se rechaza diciendo qué escribir. La etiqueta se mira antes que nada más: no hace falta base de datos.
func TestEtiquetaSinLetraDiceQueEscribir(t *testing.T) {
	_, err := (&releases.Service{}).Create(context.Background(), store.Project{}, conv.Project{}, trunks.Actor{}, 1, releases.Input{Tag: "1.0.0"})
	if !releases.IsUserError(err) || !strings.Contains(err.Error(), "«v1.0.0»") {
		t.Fatalf("%v", err)
	}
}
