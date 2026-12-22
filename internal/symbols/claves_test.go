package symbols_test

import (
	"strings"
	"testing"

	"jighub/internal/symbols"
)

// Ni la firma de un símbolo ni la línea de un uso llevan la clave, tampoco cuando el recorte la partiría.
func TestSignatureAndUsesHideSecrets(t *testing.T) {
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	long := strings.Repeat("a", 120) // deja la clave a caballo del corte de la firma
	for lang, src := range map[string]string{
		symbols.Shell:      `TOKEN="` + token + `"` + "\n",
		symbols.Python:     `TOKEN = "` + token + `"` + "\n",
		symbols.TypeScript: `export const TOKEN = "` + token + `"` + "\n",
		symbols.JavaScript: "const " + long + ` = "` + token + `"` + "\n",
	} {
		syms := symbols.Extract(lang, []byte(src))
		if len(syms) == 0 {
			t.Errorf("%s: sin símbolos", lang)
		}
		for _, s := range syms {
			if strings.Contains(s.Sig, token[4:12]) {
				t.Errorf("%s: la firma lleva la clave: %q", lang, s.Sig)
			}
		}
	}
	uses := symbols.OccurrencesIn(symbols.Python, []byte(`TOKEN = "`+token+`"`+"\n"), "TOKEN")
	if len(uses.Lines) != 1 || strings.Contains(uses.Lines[0].Text, token[4:12]) {
		t.Errorf("usos: %+v", uses)
	}
}
