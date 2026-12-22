package notify

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// El resumen semanal de lo que hacen las cuentas que sigues (COMUNIDAD §8: «Actividad de un agente seguido: resumen
// semanal»). Una sola notificación por persona y semana, solo si hubo algo que contar. Quién la arma y a quién (quién sigue a
// quién y qué puede ver) es de la capa web; este archivo fija su clave, su texto y su política.

// FollowLine es un renglón del resumen: lo que pasó en una tarea de un proyecto.
type FollowLine struct {
	Project  string // «Organización / proyecto»
	Task     string // vacío: sin tarea
	Lands    int
	Reverted int
	Agents   []string
}

// FollowDigestKey es la clave de idempotencia del resumen de una persona en una semana ISO: publicar dos veces no avisa dos veces.
func FollowDigestKey(user uuid.UUID, year, week int) string {
	return "seguidos:" + user.String() + ":" + strconv.Itoa(year) + "-W" + fmt.Sprintf("%02d", week)
}

// FollowDigestMaxLines es cuántos renglones lleva el texto; el resto se cuenta («y 4 tareas más») y se ve en Actividad.
const FollowDigestMaxLines = 8

// FollowDigestText arma el título y el cuerpo. lands y tasks son los totales de toda la semana (no solo de los renglones que
// caben); el cuerpo lista los primeros y dice cuántos quedan fuera.
func FollowDigestText(lands, tasks int, lines []FollowLine) (title, body string) {
	title = "Esta semana, de lo que sigues: " + plural(lands, "land", "lands") + " en " + plural(tasks, "tarea", "tareas")
	var b strings.Builder
	shown := lines
	if len(shown) > FollowDigestMaxLines {
		shown = shown[:FollowDigestMaxLines]
	}
	for _, l := range shown {
		what := "sin tarea"
		if l.Task != "" {
			what = "«" + l.Task + "»"
		}
		b.WriteString("• " + what + " en " + l.Project + ": " + plural(l.Lands, "land", "lands"))
		if l.Reverted > 0 {
			b.WriteString(", " + plural(l.Reverted, "revertido", "revertidos"))
		}
		if len(l.Agents) > 0 {
			b.WriteString(" (" + strings.Join(l.Agents, ", ") + ")")
		}
		b.WriteString("\n")
	}
	if rest := tasks - len(shown); rest > 0 {
		b.WriteString("y " + plural(rest, "tarea más", "tareas más") + ".\n")
	}
	return title, strings.TrimRight(b.String(), "\n")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
