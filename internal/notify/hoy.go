package notify

import (
	"strings"

	"github.com/google/uuid"
)

// El correo diario de «Hoy» (docs/diseno/RESUMEN-DEL-DIA.md): apagado por defecto, con su baja. Lleva solo cifras, nombres de
// agentes y de proyectos: ni motivos, ni títulos, ni el texto de las preguntas. Quién lo arma es la capa web.

// DayDigestKey es la clave de idempotencia del resumen de una persona en un día (AAAA-MM-DD, UTC).
func DayDigestKey(user uuid.UUID, day string) string { return "hoy:" + user.String() + ":" + day }

// DayMaxLines es cuántos agentes se listan; el resto se cuenta.
const DayMaxLines = 8

// DayCounts son las cifras del día.
type DayCounts struct {
	Changes, Reverted, Questions, Proposals, Pending int
}

// DayLine es lo de un agente.
type DayLine struct {
	Agent             string
	Changes, Reverted int
	Projects          []string
}

// DayText arma el título y el cuerpo. Los agentes llegan por nombre: no se ordenan por cuánto hicieron.
func DayText(c DayCounts, lines []DayLine) (title, body string) {
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, plural(n, one, many))
		}
	}
	add(c.Changes, "cambio de tus agentes", "cambios de tus agentes")
	add(c.Reverted, "revertido", "revertidos")
	add(c.Questions, "pregunta sin responder", "preguntas sin responder")
	add(c.Proposals, "propuesta abierta", "propuestas abiertas")
	add(c.Pending, "aviso sin ver", "avisos sin ver")
	title = "Hoy: " + strings.Join(parts, ", ")
	var b strings.Builder
	shown := lines
	if len(shown) > DayMaxLines {
		shown = shown[:DayMaxLines]
	}
	for _, l := range shown {
		b.WriteString("• " + l.Agent + ": " + plural(l.Changes, "cambio", "cambios"))
		if l.Reverted > 0 {
			b.WriteString(", " + plural(l.Reverted, "revertido", "revertidos"))
		}
		if len(l.Projects) > 0 {
			b.WriteString(" (" + strings.Join(l.Projects, ", ") + ")")
		}
		b.WriteString("\n")
	}
	if rest := len(lines) - len(shown); rest > 0 {
		b.WriteString("y " + plural(rest, "agente más", "agentes más") + ".\n")
	}
	return title, strings.TrimRight(b.String(), "\n")
}
