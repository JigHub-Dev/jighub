package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/web/vistas/vbase"
)

// Una propuesta salida de un derivado viene marcada «Desde un derivado»; con choque, el contenido que anuncia el aviso tiene que
// quedar a la vista.
func TestConChoqueSeVeElContenidoQueElAvisoAnuncia(t *testing.T) {
	vm := vbase.PropFormVM{Mode: "derivado"}
	if msg := avisoChoque(context.Background(), &vm, []proposals.FileContent{{Path: "a.go"}}); vm.Mode != "archivo" || !strings.Contains(msg, "a.go") {
		t.Errorf("modo %q, aviso %q", vm.Mode, msg)
	}
}
