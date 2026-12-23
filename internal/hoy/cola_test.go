package hoy_test

import (
	"testing"

	"jighub/internal/hoy"
)

// Con algo que revisar, el resumen no está vacío: la página lo enseña y el correo lo cuenta.
func TestResumenConAlgoQueRevisarNoEstaVacio(t *testing.T) {
	if !(hoy.Summary{}).Empty() {
		t.Fatal("sin nada es vacío")
	}
	if (hoy.Summary{ToReviewTotal: 1}).Empty() {
		t.Fatal("con una revisión pendiente no es vacío")
	}
}
