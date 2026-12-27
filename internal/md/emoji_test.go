package md

import (
	"strings"
	"testing"
)

// Los nombres con `_` se pintan también: goldmark corta el texto en cada `_` suelto.
func TestEmojiNamesWithUnderscores(t *testing.T) {
	html, err := RenderRichWith([]byte("uno :sweat_smile: y :heavy_check_mark:\n:slightly_smiling_face: a_b :no_existe: `:sweat_smile:` 10:30_15"), nil, RichOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{">😅</span>", ">✔️</span>", ">🙂</span>", "a_b :no_existe: <code", ">:sweat_smile:</code> 10:30_15"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("falta %q en %s", want, html)
		}
	}
}
