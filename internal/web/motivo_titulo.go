package web

import (
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/mensaje"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// jighub no copia en jig texto que una persona pueda borrar, porque allí no se puede reescribir: el motivo de una unión solo dice
// «(propuesta #n …)», y así lo repite jig al revertirla o repararla; el propósito del tronco de una propuesta es «Propuesta #n».
// La web pone al lado el título que la propuesta tiene ahora, leído de su sitio. Lo ve quien lee el proyecto, igual que la propuesta: solo se pasan aquí motivos de proyectos que ya
// se comprobó que quien mira puede leer.
//
// El «#n» de un motivo no basta para saber de qué propuesta habla: un derivado trae los motivos de su original y cualquiera
// puede escribirlos a mano, así que solo hay título si la marca del motivo es, en ese proyecto, la de esa propuesta (change_marks).
//
// Los punteros van siempre a una copia para pintar, nunca a algo guardado en la caché de lo leído de jig.

// proposalMotiveRE casa con los motivos sin título que escribe jighub (proposals), solos o dentro de lo que jig escribe sobre
// ellos. Los anteriores ya llevan el título escrito y se quedan como están.
var proposalMotiveRE = regexp.MustCompile(`(?:Unir|Copia de prueba) \[jh-([0-9a-f]{12})\] \(propuesta #([0-9]{1,9})(?: de @|, versión )`)

// proposalPurposeRE casa con el propósito del tronco corto de una propuesta, que además es el motivo de su primer cambio.
var proposalPurposeRE = regexp.MustCompile(`^Propuesta #([0-9]{1,9})$`)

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
			*m.text = mensaje.Titulo(*m.text)
		}
	}()
	type key struct {
		ProjectV uuid.UUID `json:"-"`
		number   int32
		token    string // "" en un propósito, que no lleva marca
	}
	wanted := map[key][]*string{}
	var projects []uuid.UUID
	var numbers []int32
	var tokens []string
	for _, m := range motives {
		var token, number string
		if all := proposalMotiveRE.FindAllStringSubmatch(*m.text, -1); all != nil {
			last := all[len(all)-1] // lo de jighub va al final
			token, number = last[1], last[2]
		} else if purpose := proposalPurposeRE.FindStringSubmatch(*m.text); purpose != nil {
			number = purpose[1]
		} else {
			continue
		}
		n, err := strconv.ParseInt(number, 10, 32)
		if err != nil {
			continue
		}
		k := key{m.ProjectV, int32(n), token}
		if wanted[k] == nil {
			projects = append(projects, k.ProjectV)
			numbers = append(numbers, k.number)
			if token != "" {
				tokens = append(tokens, token)
			}
		}
		wanted[k] = append(wanted[k], m.text)
	}
	if len(wanted) == 0 {
		return
	}
	rows, err := s.q.ListProposalTitles(ctx, store.ListProposalTitlesParams{ProjectIds: projects, Numbers: numbers, Tokens: tokens})
	if err != nil {
		slog.WarnContext(ctx, "web: no se pudieron leer los títulos de las propuestas", "error", err)
		return
	}
	titles := map[key]string{}
	for _, r := range rows {
		titles[key{r.ProjectID, r.Number, ""}] = r.Title
		if r.Token != "" {
			titles[key{r.ProjectID, r.Number, r.Token}] = r.Title
		}
	}
	for k, texts := range wanted {
		title, ok := titles[k]
		if !ok {
			continue
		}
		for _, text := range texts {
			if k.token == "" {
				*text += ": " + title
			} else {
				*text = title + " · " + *text
			}
		}
	}
}
