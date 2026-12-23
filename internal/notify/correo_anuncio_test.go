package notify_test

import (
	"strings"
	"testing"
)

// Un anuncio y una respuesta aceptada salen por correo, como prometen la ayuda de discusiones y «Para mirar».
func TestElAnuncioYLaRespuestaAceptadaSalenPorCorreo(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	var out []correo
	m := buzon(q, &out)
	aviso(t, ctx, q, p, ana, "announcement", "1", "Cambia el horario")
	aviso(t, ctx, q, p, ana, "answer_accepted", "2", "con jig test")
	enviar(t, ctx, m, 1)
	for _, want := range []string{"anunció en", "aceptó tu respuesta en"} {
		if len(out) != 1 || !strings.Contains(out[0].body, want) {
			t.Fatalf("falta %q: %+v", want, out)
		}
	}
}
