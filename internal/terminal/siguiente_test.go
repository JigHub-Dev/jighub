package terminal

import "testing"

// Cada cosa del vistazo sale con la orden entera para actuar, y un id raro no se convierte en otra orden al copiarlo.
func TestSiguientePaso(t *testing.T) {
	for _, c := range []struct{ clase, proyecto, id, agente, quiero string }{
		{"question", "o/p", "6f1c", "bot", "jh pregunta ver o/p 6f1c  (se contesta en la web)"},
		{"approval", "o/p", "A3", "bot", "jh aprobacion ver o/p A3  (después, una persona: jh aprobar o/p A3 o jh rechazar o/p A3 --motivo T)"},
		{"approval", "o/p", "v1:A3", "bot", "jh aprobacion ver o/p A3 --tronco v1  (después, una persona: jh aprobar o/p A3 --tronco v1 o jh rechazar o/p A3 --tronco v1 --motivo T)"},
		{"held_change", "o/p", "@12", "bot", "jh cambio ver o/p @12 --diff"},
		{"stalled", "o/p", "p-01", "bot/sub", "jh agente actividad bot  (para frenarlo: jh agente pausar bot)"},
		{"queue_needs_person", "o/p", "#7", "", "jh issue ver o/p 7"},
		{"red", "o/p", "4", "", "jh verificacion o/p"},
		{"halted", "o/p", "enjambre", "", ""},
		{"approval", "o/p", "A3; rm -rf ~", "", ""},
		{"deployment", "o/p $(x)", "6f1c", "", ""},
		{"stalled", "o/p", "p-01", "-x", ""},
	} {
		if got := siguientePaso(c.clase, c.proyecto, c.id, c.agente); got != c.quiero {
			t.Errorf("%s %s %q: %q, quería %q", c.clase, c.proyecto, c.id, got, c.quiero)
		}
	}
}
