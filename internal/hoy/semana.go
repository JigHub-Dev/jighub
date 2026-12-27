package hoy

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Lo que el correo (el diario y el semanal) añade al resumen de su ventana: lo que entró en tus proyectos, de quien sea, y las
// revisiones que te pidieron. Y si hay algo nuevo desde el anterior: sin eso, o sin algo nuevo en el parte, no se escribe.

// TopeCambiosSemana son los land de la semana que se miran, entre todos los proyectos visibles.
const TopeCambiosSemana = 10000

// Landed es lo que entró en un proyecto tuyo.
type Landed struct {
	Project string
	Changes int
}

// WeekReview es una revisión que te pidieron y sigue pendiente: una propuesta (#número) o un cambio ya entrado (@número).
type WeekReview struct {
	Project string
	Number  int64
	Land    bool
	At      time.Time // cuándo te la pidieron
}

// Week es lo del semanal.
type Week struct {
	Landed     []Landed // por nombre
	Changes    int      // los land de Landed
	Reviews    []WeekReview
	News       bool // hay algo posterior a la fecha que se dio; lo que solo sigue pendiente no cuenta
	Truncated  bool
	ProjectIDs []uuid.UUID // los de s más los que nombra la semana
}

// LoadWeek completa s, el resumen de siete días de user con el acceso a. Tuyos son los proyectos de los que eres miembro
// (a.Member). after es hasta dónde llegó el envío anterior; cero, o de hace más de la ventana, es la ventana entera.
func LoadWeek(ctx context.Context, q store.Querier, user uuid.UUID, a Access, s Summary, after time.Time) (Week, error) {
	out := Week{ProjectIDs: s.ProjectIDs}
	if len(a.Projects) == 0 {
		return out, nil
	}
	if after.Before(s.Since) {
		after = s.Since
	}
	l := &loader{q: q, byID: map[uuid.UUID]store.Project{}, orgs: map[uuid.UUID]string{}, named: map[uuid.UUID]bool{}}
	ids := make([]uuid.UUID, 0, len(a.Projects))
	for _, p := range a.Projects {
		l.byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	for _, id := range s.ProjectIDs {
		l.named[id] = true
	}
	member := map[uuid.UUID]bool{}
	yours := func(id uuid.UUID) bool {
		ok, seen := member[id]
		if !seen {
			p, visible := l.byID[id]
			ok = visible && a.Member != nil && a.Member(p)
			member[id] = ok
		}
		return ok
	}
	changes := func(since time.Time) ([]store.TodayChangesRow, error) {
		return q.TodayChanges(ctx, store.TodayChangesParams{UserID: user, Projects: ids, Since: pgtype.Timestamptz{Time: since, Valid: true}, Tope: TopeCambiosSemana})
	}

	week, err := changes(s.Since)
	if err != nil {
		return out, fmt.Errorf("resumen semanal: cambios: %w", err)
	}
	out.Truncated = len(week) == TopeCambiosSemana
	landed := map[string]int{}
	for _, c := range week {
		if !yours(c.ProjectID) {
			continue
		}
		if project := l.name(ctx, c.ProjectID); project != "" {
			landed[project]++
			out.Changes++
		}
	}
	for name, n := range landed {
		out.Landed = append(out.Landed, Landed{Project: name, Changes: n})
	}
	sort.Slice(out.Landed, func(i, j int) bool { return out.Landed[i].Project < out.Landed[j].Project })

	review := func(id uuid.UUID, number int64, land bool, at time.Time) {
		if project := l.name(ctx, id); project != "" {
			out.Reviews = append(out.Reviews, WeekReview{Project: project, Number: number, Land: land, At: at})
			out.News = out.News || at.After(after)
		}
	}
	proposals, err := q.WeeklyProposalReviews(ctx, store.WeeklyProposalReviewsParams{UserID: user, Projects: ids, MaxRows: ListMax})
	if err != nil {
		return out, fmt.Errorf("resumen semanal: propuestas por revisar: %w", err) // idioma: no
	}
	for _, p := range proposals {
		review(p.ProjectID, int64(p.Number), false, p.CreatedAt.Time)
	}
	lands, err := q.WeeklyLandReviews(ctx, store.WeeklyLandReviewsParams{UserID: user, Projects: ids, MaxRows: ListMax})
	if err != nil {
		return out, fmt.Errorf("resumen semanal: cambios por revisar: %w", err) // idioma: no
	}
	for _, r := range lands {
		review(r.ProjectID, r.Tx, true, r.CreatedAt.Time)
	}

	// Novedades: un land en lo tuyo o de tus agentes, una reversión, una pregunta (o una que siguió sin respuesta), un anuncio
	// pedido o una propuesta movida después de `after`.
	// Los avisos sin ver no llevan fecha aquí y ya tienen su propio correo: no bastan.
	recent := week
	if after.After(s.Since) {
		if recent, err = changes(after); err != nil {
			return out, fmt.Errorf("resumen semanal: novedades: %w", err)
		}
	}
	out.News = out.News ||
		slices.ContainsFunc(recent, func(c store.TodayChangesRow) bool { return c.Mine || yours(c.ProjectID) }) ||
		slices.ContainsFunc(s.Reverts, func(r Revert) bool { return r.At.After(after) }) ||
		slices.ContainsFunc(s.Questions, func(x Question) bool { return x.At.After(after) }) ||
		slices.ContainsFunc(s.Proceeded, func(x Question) bool { return x.Closed.After(after) }) ||
		slices.ContainsFunc(s.Proposals, func(p Proposal) bool { return p.At.After(after) }) ||
		slices.ContainsFunc(s.Announcements, func(x Announcement) bool { return x.At.After(after) })

	out.ProjectIDs = nil
	for id := range l.named {
		out.ProjectIDs = append(out.ProjectIDs, id)
	}
	slices.SortFunc(out.ProjectIDs, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	return out, l.err
}
