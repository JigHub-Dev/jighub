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

// FollowNews es algo de lo que se sigue que no es trabajo: un proyecto nuevo, un anuncio o una versión. De un anuncio o de
// una versión no viaja el título: el aviso queda guardado y lo anunciado se puede ocultar o retirar después.
type FollowNews struct {
	Project      string // «Organización / proyecto»
	Announcement bool   // false: proyecto nuevo
	Topic        string // el tema seguido por el que sale un proyecto nuevo; vacío: de una organización seguida
	Version      string // etiqueta de la versión publicada; vacía: no es una versión
}

// FollowDigestWithNews añade al resumen lo que no es trabajo. title y body son los de FollowDigestText, o vacíos si en la
// semana no hubo trabajo. Sin novedades devuelve lo que recibe.
func FollowDigestWithNews(title, body string, news []FollowNews) (string, string) {
	if len(news) == 0 {
		return title, body
	}
	projects, announcements, releases := 0, 0, 0
	var b strings.Builder
	b.WriteString(body)
	for i, n := range news {
		switch {
		case n.Version != "":
			releases++
		case n.Announcement:
			announcements++
		default:
			projects++
		}
		if i >= FollowDigestMaxLines {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		switch {
		case n.Version != "":
			b.WriteString("• Versión " + n.Version + " de " + n.Project)
		case n.Announcement:
			b.WriteString("• Anuncio nuevo en " + n.Project)
		case n.Topic != "":
			b.WriteString("• Proyecto nuevo del tema " + n.Topic + ": " + n.Project)
		default:
			b.WriteString("• Proyecto nuevo: " + n.Project)
		}
	}
	if rest := len(news) - FollowDigestMaxLines; rest > 0 {
		b.WriteString("\ny " + plural(rest, "novedad más", "novedades más") + ".")
	}
	if title == "" {
		var parts []string
		if projects > 0 {
			parts = append(parts, plural(projects, "proyecto nuevo", "proyectos nuevos"))
		}
		if announcements > 0 {
			parts = append(parts, plural(announcements, "anuncio", "anuncios"))
		}
		if releases > 0 {
			parts = append(parts, plural(releases, "versión nueva", "versiones nuevas"))
		}
		last := len(parts) - 1
		list := parts[last]
		if last > 0 {
			list = strings.Join(parts[:last], ", ") + " y " + list
		}
		title = "Esta semana, de lo que sigues: " + list
	}
	return title, b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
