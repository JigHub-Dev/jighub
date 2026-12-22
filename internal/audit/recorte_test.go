package audit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClip(t *testing.T) {
	long := strings.Repeat("ñ", 4000)
	in := map[string]any{"ruta": long, "n": 3, "lista": []string{long}, "dentro": map[string]any{"a": []any{long}}}
	out := clipValue(in).(map[string]any)
	for name, s := range map[string]string{
		"ruta": out["ruta"].(string), "lista": out["lista"].([]string)[0], "dentro": out["dentro"].(map[string]any)["a"].([]any)[0].(string),
	} {
		if len(s) > maxText || !utf8.ValidString(s) {
			t.Errorf("%s: %d bytes, válido %v", name, len(s), utf8.ValidString(s))
		}
	}
	if out["n"] != 3 || in["ruta"] != long {
		t.Error("lo que no es texto se queda igual y la entrada no se toca")
	}
}
