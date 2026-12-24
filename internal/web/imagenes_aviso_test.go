package web

import (
	"strings"
	"testing"

	"jighub/internal/conv"
)

// Un texto con demasiadas imágenes no es un texto largo: el aviso de la web dice cuál de las dos cosas pasó.
func TestAvisoDeDemasiadasImagenes(t *testing.T) {
	for err, quiere := range map[error]string{conv.ErrImages: "imágenes", conv.ErrTooLong: "demasiado largo"} {
		for _, code := range []string{flashFor(err), issueFlash(err)} {
			if f := flashTexts[code]; f[0] != "aviso" || !strings.Contains(f[1], quiere) {
				t.Errorf("%v: aviso %q = %q, quiere %q", err, code, f[1], quiere)
			}
		}
	}
}
