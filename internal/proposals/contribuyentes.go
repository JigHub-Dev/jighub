package proposals

// Quién puso algo en una propuesta. Se anota aquí y lo lee un solo sitio, approvals.contributed, por el que pasan todas las
// aprobaciones de zonas protegidas: nadie aprueba lo que en parte es suyo. Nunca se quita a nadie.

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// sourceAuthors son quienes pusieron algo en los cambios del rango que se trae de otro proyecto: quienes los escribieron y
// lanzaron a sus agentes, quienes editaron sus sugerencias y lo que anotaron las propuestas de allí. El log se pide por páginas
// porque jigd puede dar menos de lo pedido; un rango que no se puede leer entero no se acepta.
func (s *Service) sourceAuthors(ctx context.Context, src SourceInput) ([]string, error) {
	const pages = 40
	var names []string
	ran := map[string][2]int64{} // cada agente del rango, del primer al último momento
	to := src.To
	for range pages {
		lr, err := s.jig.Log(jigd.WithTrunk(ctx, src.Trunk), src.Project.JigdProject, src.From+1, to, 500)
		if err != nil {
			return nil, err
		}
		oldest := uint64(0)
		for _, r := range lr.Records {
			if oldest == 0 || r.Tx < oldest {
				oldest = r.Tx
			}
			names = append(names, r.Agent)
			names = append(names, approvals.Editors(r.Motive)...)
			at, ok := ran[r.Agent]
			if !ok {
				at = [2]int64{r.TimeUnixMs, r.TimeUnixMs}
			}
			ran[r.Agent] = [2]int64{min(at[0], r.TimeUnixMs), max(at[1], r.TimeUnixMs)}
			if r.Human != nil {
				names = append(names, *r.Human)
			}
			if r.Responsible != nil && strings.HasPrefix(r.Responsible.ID, "user:") {
				names = append(names, r.Responsible.ID)
			}
		}
		if oldest <= src.From+1 {
			// El origen puede ser de otra organización: se lee como ella.
			sctx := rls.WithOrg(ctx, src.Project.OrgID)
			// Las propuestas entran en `principal`, con sus @N: de otro tronco no se sabe cuáles lleva, así que cuentan todas las
			// unidas de ese proyecto. De más solo impide aprobar a alguien; de menos, dejaría aprobar lo propio.
			after, upto := int64(src.From), int64(src.To)
			if src.Trunk != "" {
				after, upto = 0, math.MaxInt64
			}
			rows, err := s.q.ListMergedProposalContributors(sctx, store.ListMergedProposalContributorsParams{ProjectID: src.Project.ID, After: after, Upto: upto})
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				names = append(append(names, r.ByName, approvals.SuggestedBy(r.Note)), r.Contributors...)
			}
			for agent, at := range ran {
				live := approvals.Span{}
				if at[0] > 0 {
					live = approvals.SpanOf(at[0], at[1])
				}
				ids, err := approvals.Launchers(sctx, s.q, src.Project.OrgID, agent, live)
				if err != nil {
					return nil, err
				}
				for _, id := range ids {
					names = append(names, "user:"+id.String())
				}
			}
			slices.Sort(names)
			return slices.DeleteFunc(slices.Compact(names), func(n string) bool { return n == "" }), nil
		}
		to = oldest - 1
	}
	return nil, diTexto(textos.RevisionCompararPropRangoGrande)
}

// noteContributors anota en la propuesta a quien sube la versión, a quien responde por su token (quien lanzó un agente) y a
// extra (quienes escribieron lo que se trae) y, aparte, a suggesters (quienes sugirieron o editaron lo que se aplica).
func noteContributors(ctx context.Context, q store.Querier, proposal uuid.UUID, u store.User, extra, suggesters []string) error {
	names := append([]string{"user:" + u.ID.String()}, extra...)
	if who, ok := authz.ActorFrom(ctx); ok {
		for _, id := range []uuid.UUID{who.ID, tokens.Backer(who)} {
			if id != uuid.Nil && id != u.ID {
				names = append(names, "user:"+id.String())
			}
		}
	}
	return q.AddProposalContributors(ctx, store.AddProposalContributorsParams{ID: proposal, Names: names, Suggesters: suggesters})
}
