package web

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/firmado"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/releases"
	"jighub/internal/rls"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// El título de la propuesta al lado de un motivo que solo nombra «propuesta #n» lo pone autoria.Titular, el mismo que usan
// la API, MCP y `jh`. Los punteros van siempre a una copia para pintar, nunca a algo guardado en la caché de lo leído de jig.

// motiveIn es un motivo (o propósito) por pintar y el proyecto de su cambio.
type motiveIn struct {
	ProjectV uuid.UUID `json:"-"`
	text     *string
	// de, si no es nil, es el sitio donde la pantalla pinta de qué propuesta viene; sin él va detrás del título.
	de *vbase.DeLaPropuesta
}

// motiveFields son los motivos de una lista, para pedir sus títulos de una vez.
func motiveFields[T any](rows []T, motive func(*T) *string) []*string {
	out := make([]*string, len(rows))
	for i := range rows {
		out[i] = motive(&rows[i])
	}
	return out
}

func histMotive(r *vcodigo.HistRow) *string  { return &r.Motive }
func blameMotive(l *vbase.BlameLine) *string { return &l.Motive }

// titleWork pone los títulos en el trabajo de una persona, que cruza proyectos.
func (s *Server) titleWork(ctx context.Context, work []community.Work) {
	in := make([]motiveIn, len(work))
	for i := range work {
		in[i] = motiveIn{ProjectV: work[i].ProjectID, text: &work[i].Motive}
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

// titleSummary pone los títulos en el resumen de una versión, que se guarda sin ellos. Devuelve de qué propuesta viene cada
// cambio, por su referencia (releases.TxRef).
func (s *Server) titleSummary(ctx context.Context, project uuid.UUID, sum releases.Summary) map[string]vbase.DeLaPropuesta {
	var items []*releases.Item
	for i := range sum.Tasks {
		for k := range sum.Tasks[i].Items {
			items = append(items, &sum.Tasks[i].Items[k])
		}
	}
	for i := range sum.Undone {
		items = append(items, &sum.Undone[i])
	}
	return titleListed(ctx, s, project, items, func(it **releases.Item) string { return releases.TxRef((*it).Trunk, (*it).Tx) },
		func(it **releases.Item) *string { return &(*it).Motive })
}

// titleTrunk pone los títulos de unas filas del Tronco, que pintan al lado de qué propuesta viene cada una.
func (s *Server) titleTrunk(ctx context.Context, project uuid.UUID, rows []vbase.TrunkRow) {
	in := make([]motiveIn, len(rows))
	for i := range rows {
		in[i] = motiveIn{project, &rows[i].Motive, &rows[i].De}
	}
	s.titleMotivesIn(ctx, in)
}

// titleListed es titleMotives para las listas que pintan aparte, con su enlace, de qué propuesta viene cada cambio: lo devuelve
// por la clave de su fila.
func titleListed[T any, K comparable](ctx context.Context, s *Server, project uuid.UUID, rows []T, key func(*T) K, motive func(*T) *string) map[K]vbase.DeLaPropuesta {
	in := make([]motiveIn, len(rows))
	from := make([]vbase.DeLaPropuesta, len(rows))
	for i := range rows {
		in[i] = motiveIn{project, motive(&rows[i]), &from[i]}
	}
	s.titleMotivesIn(ctx, in)
	out := map[K]vbase.DeLaPropuesta{}
	for i := range rows {
		if from[i].Texto != "" {
			out[key(&rows[i])] = from[i]
		}
	}
	return out
}

func histTx(r *vcodigo.HistRow) uint64    { return r.Tx }
func recordTx(r *jigd.Record) uint64      { return r.Tx }
func recordMotive(r *jigd.Record) *string { return &r.Motive }

// titleMotives es titleMotivesIn para los motivos de un solo proyecto.
func (s *Server) titleMotives(ctx context.Context, project uuid.UUID, motives ...*string) {
	in := make([]motiveIn, len(motives))
	for i, m := range motives {
		in[i] = motiveIn{ProjectV: project, text: m}
	}
	s.titleMotivesIn(ctx, in)
}

// titleMotivesIn hace una sola consulta para todos; si falla, se quedan sin título de propuesta. Siempre deja de cada motivo lo
// que se lista, su primera línea útil (internal/mensaje): el mensaje entero solo se lee al abrir el cambio. De un cambio
// unido desde una propuesta se lista su título, y aparte de qué propuesta viene. Lo que jig o jighub escribieron solos sale en el
// idioma de quien mira (textos.MotivoGuardado).
func (s *Server) titleMotivesIn(ctx context.Context, motives []motiveIn) {
	procs := make([]autoria.Procedencia, len(motives))
	stored := make([]string, len(motives))
	for i, m := range motives {
		stored[i] = *m.text
	}
	defer func() {
		origins := map[uuid.UUID]string{}
		for i, m := range motives {
			line := mensaje.Titulo(*m.text)
			// Solo lo que autoria.Titular ató a una propuesta: la forma del motivo la puede escribir cualquiera.
			if title, _, ok := firmado.Unido(line); ok && procs[i].Numero > 0 {
				d := s.deLaPropuesta(ctx, procs[i], origins)
				line = title
				if m.de != nil {
					*m.de = d
				} else {
					line += " · " + d.Texto
				}
			} else if raw := stored[i]; strings.HasPrefix(line, raw+": ") { // «Propuesta #n»: detrás va su título
				line = textos.MotivoGuardado(ctx, raw) + line[len(raw):]
			} else {
				line = textos.MotivoGuardado(ctx, line)
			}
			*m.text = mensaje.EnIdioma(ctx, line)
		}
	}()
	in := make([]autoria.Motivo, len(motives))
	for i, m := range motives {
		in[i] = autoria.Motivo{ProjectV: m.ProjectV, Texto: m.text, De: &procs[i]}
	}
	if err := autoria.Titular(ctx, s.q, in); err != nil {
		slog.WarnContext(ctx, "web: no se pudieron leer los títulos de las propuestas", "error", err)
	}
}

// deLaPropuesta es lo que va al lado del título. De un original solo se dice el nombre, y se enlaza, si lo ve cualquiera sin
// cuenta. origins guarda los ya mirados.
func (s *Server) deLaPropuesta(ctx context.Context, p autoria.Procedencia, origins map[uuid.UUID]string) vbase.DeLaPropuesta {
	d := vbase.DeLaPropuesta{Numero: p.Numero, Propia: p.Origen == uuid.Nil}
	if !d.Propia {
		name, seen := origins[p.Origen]
		if !seen {
			name = s.publicName(ctx, p.Origen)
			origins[p.Origen] = name
		}
		d.De = name
	}
	if d.De != "" {
		d.Texto = textos.CodigoVerDeLaPropuestaDe.T(ctx, d.Numero, d.De)
	} else {
		d.Texto = textos.CodigoVerDeLaPropuesta.T(ctx, d.Numero)
	}
	return d
}

// publicName es «org/proyecto» si cualquiera lo ve; si no, o si no se pudo leer, vacío.
func (s *Server) publicName(ctx context.Context, id uuid.UUID) string {
	all := rls.Maintenance(ctx, "web: el nombre de un original que se ve sin cuenta") // idioma: no (motivo interno de RLS)
	p, err := s.q.GetProjectByID(all, id)
	if err != nil || !s.canViewThere(ctx, p, nil) {
		return ""
	}
	org, err := s.q.GetOrg(all, p.OrgID)
	if err != nil {
		return ""
	}
	return org.Slug + "/" + p.Slug
}
