package proposals

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// La lista de propuestas de una persona a través de sus proyectos. Qué proyectos entran lo decide quien llama con authz: aquí no
// se mira ningún permiso.

// AcrossFilter dice qué propuestas de esos proyectos se quieren.
type AcrossFilter struct {
	Projects []uuid.UUID
	State    string    // open | merged | closed
	Me       uuid.UUID // la persona que mira
	Mine     bool      // solo las suyas y las de sus agentes
	ToReview bool      // solo las abiertas y listas que no son suyas y la revisión exigida le deja unir
	Page     int       // desde 1
	Asked    bool      // solo las abiertas en las que le pidieron revisar y no ha comentado
	// Limit y Skip cambian el tamaño y el comienzo de la página (la API pagina por cursor); con Limit en 0 manda Page.
	Limit, Skip int
}

// AcrossItem es una propuesta con el proyecto en que está.
type AcrossItem struct {
	Project uuid.UUID
	Proposal
}

// Across devuelve una página, las movidas más recientemente primero, y cuántas hay en total (0 si la página se pasa del final).
func (s *Service) Across(ctx context.Context, f AcrossFilter) ([]AcrossItem, int, error) {
	if len(f.Projects) == 0 {
		return nil, 0, nil
	}
	limit, skip := f.Limit, f.Skip
	if limit == 0 {
		limit, skip = PerPage, (max(f.Page, 1)-1)*PerPage
	}
	except := []uuid.UUID{}
	if f.ToReview {
		var err error
		if except, err = s.vetoedToReview(ctx, f.Projects, f.Me); err != nil {
			return nil, 0, err
		}
	}
	rows, err := s.q.ListProposalsAcross(ctx, store.ListProposalsAcrossParams{ProjectIds: f.Projects, State: f.State, OnlyMine: f.Mine,
		ToReview: f.ToReview, Asked: f.Asked, Me: f.Me, ExceptIds: except, MaxRows: int32(limit), SkipRows: int32(skip)})
	if err != nil {
		return nil, 0, err
	}
	var out []AcrossItem
	total := 0
	for _, r := range rows {
		pr := fromRow(r.Proposal)
		pr.Files, pr.Added, pr.Removed = int(r.Files), int(r.Added), int(r.Removed)
		out = append(out, AcrossItem{Project: r.Proposal.ProjectID, Proposal: pr})
		total = int(r.TotalCount)
	}
	return out, total, nil
}

// AwaitingReview dice en cuáles de esos proyectos hay alguna propuesta abierta y lista que no es de esa persona.
func (s *Service) AwaitingReview(ctx context.Context, projects []uuid.UUID, me uuid.UUID) ([]uuid.UUID, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	return s.q.ListProjectsAwaitingReview(ctx, store.ListProjectsAwaitingReviewParams{ProjectIds: projects, Me: me})
}
