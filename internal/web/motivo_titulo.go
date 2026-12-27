package web

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/mensaje"
	"jighub/internal/releases"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// El título de la propuesta al lado de un motivo que solo nombra «propuesta #n» lo pone autoria.Titular, el mismo que usan
// la API, MCP y `jh`. Los punteros van siempre a una copia para pintar, nunca a algo guardado en la caché de lo leído de jig.

// motiveIn es un motivo (o propósito) por pintar y el proyecto de su cambio.
type motiveIn struct {
	ProjectV uuid.UUID `json:"-"`
	text     *string
}

// motiveFields son los motivos de una lista, para pedir sus títulos de una vez.
func motiveFields[T any](rows []T, motive func(*T) *string) []*string {
	out := make([]*string, len(rows))
	for i := range rows {
		out[i] = motive(&rows[i])
	}
	return out
}

func trunkMotive(r *vbase.TrunkRow) *string  { return &r.Motive }
func histMotive(r *vcodigo.HistRow) *string  { return &r.Motive }
func blameMotive(l *vbase.BlameLine) *string { return &l.Motive }

// titleWork pone los títulos en el trabajo de una persona, que cruza proyectos.
func (s *Server) titleWork(ctx context.Context, work []community.Work) {
	in := make([]motiveIn, len(work))
	for i := range work {
		in[i] = motiveIn{work[i].ProjectID, &work[i].Motive}
	}
	s.titleMotivesIn(ctx, in)
}

// titleLinks pone los títulos en los enlaces a cambios del proyecto («@N»), cuyo título es su motivo.
func (s *Server) titleLinks(ctx context.Context, project uuid.UUID, links []conv.Link) {
	var motives []*string
	for i := range links {
		if strings.HasPrefix(links[i].Label, "@") {
			motives = append(motives, &links[i].Title)
		}
	}
	s.titleMotives(ctx, project, motives...)
}

// titleSummary pone los títulos en el resumen de una versión, que se guarda sin ellos.
func (s *Server) titleSummary(ctx context.Context, project uuid.UUID, sum releases.Summary) {
	var motives []*string
	for i := range sum.Tasks {
		motives = append(motives, motiveFields(sum.Tasks[i].Items, func(it *releases.Item) *string { return &it.Motive })...)
	}
	motives = append(motives, motiveFields(sum.Undone, func(it *releases.Item) *string { return &it.Motive })...)
	s.titleMotives(ctx, project, motives...)
}

// titleMotives es titleMotivesIn para los motivos de un solo proyecto.
func (s *Server) titleMotives(ctx context.Context, project uuid.UUID, motives ...*string) {
	in := make([]motiveIn, len(motives))
	for i, m := range motives {
		in[i] = motiveIn{project, m}
	}
	s.titleMotivesIn(ctx, in)
}

// titleMotivesIn hace una sola consulta para todos; si falla, se quedan sin título de propuesta. Siempre deja de cada motivo lo
// que se lista, su primera línea útil (internal/mensaje): el mensaje entero solo se lee al abrir el cambio.
func (s *Server) titleMotivesIn(ctx context.Context, motives []motiveIn) {
	defer func() {
		for _, m := range motives {
			*m.text = mensaje.EnIdioma(ctx, mensaje.Titulo(*m.text))
		}
	}()
	in := make([]autoria.Motivo, len(motives))
	for i, m := range motives {
		in[i] = autoria.Motivo{ProjectV: m.ProjectV, Texto: m.text}
	}
	if err := autoria.Titular(ctx, s.q, in); err != nil {
		slog.WarnContext(ctx, "web: no se pudieron leer los títulos de las propuestas", "error", err)
	}
}
