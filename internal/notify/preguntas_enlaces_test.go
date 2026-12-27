package notify

import (
	"context"
	"strings"
	"testing"
)

// El correo de una pregunta trae un enlace por opción, a la web y sin contestar nada por sí solo; lo que escribió el agente no
// cuela direcciones propias.
func TestEnlacesDeLasOpcionesDeUnaPregunta(t *testing.T) {
	got := answerLinks(context.Background(), "https://jh.example", "/o/p/preguntas#p-abc", []byte(`{"opciones":["sí","mira https://malo.example"]}`))
	if len(got) != 2 {
		t.Fatalf("enlaces: %q", got)
	}
	if want := "https://jh.example/o/p/preguntas?contestar=abc&opcion=1&de_aviso=p-abc#p-abc"; !strings.HasSuffix(got[0], want) {
		t.Errorf("primero: %q", got[0])
	}
	if strings.Contains(got[1], "https://malo.example") {
		t.Errorf("la opción cuela un enlace: %q", got[1])
	}
	for _, detail := range []string{`{}`, `{"opciones":[]}`, `no es json`} {
		if l := answerLinks(context.Background(), "https://jh.example", "/o/p/preguntas#p-abc", []byte(detail)); l != nil {
			t.Errorf("%s: %q", detail, l)
		}
	}
}
