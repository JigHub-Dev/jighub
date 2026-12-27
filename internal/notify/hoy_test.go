package notify_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
)

func TestTextoDelResumenDelDia(t *testing.T) {
	lines := make([]notify.DayLine, 10)
	for i := range lines {
		lines[i] = notify.DayLine{Agent: "a" + string(rune('a'+i)), Changes: 1, Projects: []string{"equipo/jig"}}
	}
	lines[0].Reverted = 1
	title, body := notify.DayText(context.Background(), notify.DayCounts{Changes: 10, Reverted: 1, Questions: 2}, lines)
	if title != "Hoy: 10 cambios de tus agentes, 1 revertido, 2 preguntas sin responder" {
		t.Errorf("título: %q", title)
	}
	if !strings.Contains(body, "• aa: 1 cambio, 1 revertido (equipo/jig)") || !strings.Contains(body, "y 2 agentes más.") {
		t.Errorf("cuerpo: %q", body)
	}
}

func TestElResumenDelDiaNombraLoQueSiguioSinRespuesta(t *testing.T) {
	title, body := notify.DayText(context.Background(), notify.DayCounts{Proceeded: 1, Unanswered: []string{"equipo/jig · robot: ¿cuál? · siguió con: SQLite"}}, nil)
	if title != "Hoy: 1 pregunta que siguió sin respuesta" {
		t.Errorf("título: %q", title)
	}
	if !strings.Contains(body, "Siguieron sin respuesta (nadie lo aprobó):\n• equipo/jig · robot: ¿cuál? · siguió con: SQLite") {
		t.Errorf("cuerpo: %q", body)
	}
}

func TestElResumenDelDiaSaleAlMomentoYSoloASuPersona(t *testing.T) {
	u := uuid.New()
	d := notify.Plan(notify.Event{Kind: notify.KindDayDigest, Targets: []uuid.UUID{u}}, notify.Who{})
	if len(d) != 1 || d[0].User != u || d[0].Urgency != notify.Immediate {
		t.Fatalf("reparto: %+v", d)
	}
}

// Lo que espera respuesta de quien mantiene sale en una sola línea del semanal.
func TestElSemanalDiceLoQueEsperaRespuesta(t *testing.T) {
	_, body := notify.DayText(context.Background(), notify.DayCounts{Week: true, Awaiting: []string{"equipo/jig 2", "equipo/app 1"}}, nil)
	if !strings.Contains(body, "Esperan tu respuesta desde hace más de una semana: equipo/jig 2, equipo/app 1.") {
		t.Fatalf("cuerpo: %q", body)
	}
}
