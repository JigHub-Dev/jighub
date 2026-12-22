package accounts

import (
	"testing"

	"jighub/internal/conv"
)

func TestEtiquetasVanAparte(t *testing.T) {
	if textClass(conv.WriteLabel) == textClass(conv.WriteComment) {
		t.Fatal("poner etiquetas no debe gastar el cupo de comentarios")
	}
}
