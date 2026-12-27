package revert_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/revert"
	"jighub/internal/textos"
)

// Lo que se apunta de un deshacer parado va en español; a quien mira en inglés se le dice en inglés. El choque se reconoce por
// el texto que escribe ClashError: si ese texto cambia, esto lo dice.
func TestStopReasonInTheReadersLanguage(t *testing.T) {
	en := idioma.Con(context.Background(), "en")
	clash := &revert.ClashError{Tx: 7, Tip: 9, Clashes: []proposals.Clash{{Path: "src/a.js"}, {Path: "b.txt"}}}
	for why, want := range map[string]string{
		clash.Error():                     "@7 clashes with what landed after it in src/a.js, b.txt.",
		textos.PedidoParoTiempo.En("es"):  "It ran out of time.",
		textos.PedidoParoAprobar.En("es"): "It waits for an approval.",
		"":                                "It was cut off halfway.",
		// Lo que no se sabe traducir se enseña tal cual: sin el motivo, la persona no sabe qué arreglar.
		"algo que jig dijo en su idioma": "@3 was not reverted. The recorded reason: algo que jig dijo en su idioma",
		jigd.ReviewMessage:               "This project requires review",
		textos.PedidoParoNuevos.T(idioma.Con(context.Background(), "es"), "@11 @12"): "landed while it was being undone: @11 @12.",
	} {
		if got := revert.StopReasonIn(en, 3, why); !strings.Contains(got, want) {
			t.Errorf("%q: %q no dice %q", why, got, want)
		}
	}
	if !revert.TimedOut(textos.PedidoParoTiempo.En("es")) || revert.TimedOut(clash.Error()) {
		t.Error("solo seguir basta cuando faltó tiempo")
	}
}
