package notify

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/textos"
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

// FollowDigestMaxLines es cuántos renglones lleva el texto; el resto se cuenta («y 4 tareas más»).
const FollowDigestMaxLines = 8

// FollowDigestText arma el título y el cuerpo. lands y tasks son los totales de toda la semana (no solo de los renglones que
// caben); el cuerpo lista los primeros y dice cuántos quedan fuera.
func FollowDigestText(ctx context.Context, lands, tasks int, lines []FollowLine) (title, body string) {
	title = textos.EnjambreAccesoSigueTitulo.T(ctx, textos.EnjambreAccesoSigueLands.T(ctx, lands), textos.EnjambreAccesoSigueTareas.T(ctx, tasks))
	var b strings.Builder
	shown := lines
	if len(shown) > FollowDigestMaxLines {
		shown = shown[:FollowDigestMaxLines]
	}
	for _, l := range shown {
		what := textos.EnjambreAccesoSigueSinTarea.T(ctx)
		if l.Task != "" {
			what = textos.EnjambreAccesoSegEntreComillas.T(ctx, l.Task)
		}
		b.WriteString(textos.EnjambreAccesoSigueRenglon.T(ctx, what, l.Project, textos.EnjambreAccesoSigueLands.T(ctx, l.Lands)))
		if l.Reverted > 0 {
			b.WriteString(", " + textos.EnjambreAccesoSigueRevertidos.T(ctx, l.Reverted))
		}
		if len(l.Agents) > 0 {
			b.WriteString(" (" + strings.Join(l.Agents, ", ") + ")")
		}
		b.WriteString("\n")
	}
	if rest := tasks - len(shown); rest > 0 {
		b.WriteString(textos.EnjambreAccesoSigueTareasMas.T(ctx, rest) + "\n")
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
func FollowDigestWithNews(ctx context.Context, title, body string, news []FollowNews) (string, string) {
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
			b.WriteString(textos.EnjambreAccesoSigueVersion.T(ctx, n.Version, n.Project))
		case n.Announcement:
			b.WriteString(textos.EnjambreAccesoSigueAnuncio.T(ctx, n.Project))
		case n.Topic != "":
			b.WriteString(textos.EnjambreAccesoSigueProyectoDeTema.T(ctx, n.Topic, n.Project))
		default:
			b.WriteString(textos.EnjambreAccesoSigueProyectoNuevo.T(ctx, n.Project))
		}
	}
	if rest := len(news) - FollowDigestMaxLines; rest > 0 {
		b.WriteString("\n" + textos.EnjambreAccesoSigueNovedadesMas.T(ctx, rest))
	}
	if title == "" {
		var parts []string
		if projects > 0 {
			parts = append(parts, textos.EnjambreAccesoSigueNProyectos.T(ctx, projects))
		}
		if announcements > 0 {
			parts = append(parts, textos.EnjambreAccesoSigueNAnuncios.T(ctx, announcements))
		}
		if releases > 0 {
			parts = append(parts, textos.EnjambreAccesoSigueNVersiones.T(ctx, releases))
		}
		last := len(parts) - 1
		list := parts[last]
		if last > 0 {
			list = strings.Join(parts[:last], ", ") + textos.EnjambreAccesoSigueY.T(ctx) + list
		}
		title = textos.EnjambreAccesoSigueNovedadesTitulo.T(ctx, list)
	}
	return title, b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
