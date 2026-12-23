package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/proposals"
)

// Ver solo lo que cambió entre dos versiones marca el lado nuevo con los informes de la versión actual.
func TestMarcasAlCompararVersiones(t *testing.T) {
	const marks = "/equipo/jig/propuestas/1/analisis/2"
	vm := PropVM{CV: ChangeVM{Base: "/equipo/jig/propuestas/1"}, P: proposals.Proposal{Number: 1, Rev: 2}, Analysis: marks,
		Compara: &PropCompara{From: 1}}
	var b strings.Builder
	if err := propComparaView(vm).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `data-analisis="`+marks+`"`) {
		t.Errorf("la comparación no dice de dónde salen las marcas:\n%s", b.String())
	}
}
