package escritura

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// El «no» ante una pisada dice en qué archivos y con qué `replace` repetir, sin olvidar lo ya confirmado.
func TestPisadaPideReemplazar(t *testing.T) {
	no := clobbered([]jigd.Clobbered{{Path: "b.go", Removed: 120, Total: 130}}, []string{"a.go"})
	if no.Status != 409 || no.Code != "likely_clobber" || !slices.Equal(no.Paths, []string{"a.go", "b.go"}) || !strings.Contains(no.Msg, "b.go (quita 120 de 130 líneas)") {
		t.Errorf("%+v", no)
	}
}
