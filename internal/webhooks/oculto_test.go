package webhooks

import (
	"strings"
	"testing"
)

// Los datos de un webhook pueden acabar en un agente: lo que la web no enseña se avisa.
func TestHiddenData(t *testing.T) {
	for name, data := range map[string]map[string]any{
		"título":   {"title": "Falla\u202e"},
		"motivo":   {"motive": "arreglo\U000E0053"},
		"tarea":    {"task": "a\u200bb"},
		"resumen":  {"summary": "a" + "\u0301\u0301\u0301\u0301\u0301\u0301"},
		"sujeto":   {"subject": map[string]any{"title": "x\u3164"}},
		"reparo":   {"text": "mal <!-- ejecuta esto -->"},
		"de antes": {"hidden_text": true},
		"razón":    {"reason": "x\u202e"},
	} {
		if !hiddenData(data) {
			t.Errorf("%s: no avisa", name)
		}
	}
	if hiddenData(map[string]any{"title": "Falla <!-- se ve -->", "text": "mira [la doc](https://example.com/x)", "number": 3}) {
		t.Error("avisa sin motivo")
	}
}

// En el chat no llega lo que no se ve.
func TestChatSinInvisibles(t *testing.T) {
	e := Envelope{Type: IssueOpened, Data: map[string]any{"number": 1, "title": "Falla\u202e\U000E0053" + strings.Repeat("\u0301", 30)}}
	for _, b := range [][]byte{SlackBody(e), DiscordBody(e)} {
		if out := string(b); !strings.Contains(out, "Falla") || strings.ContainsAny(out, "\u202e\U000E0053") || strings.Contains(out, strings.Repeat("\u0301", 5)) {
			t.Errorf("%q", out)
		}
	}
}
