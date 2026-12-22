package proposals

// Cuáles esperan para unirse solas, fuera de la ficha (docs/diseno/UNIR-CUANDO-PASE.md): las listas entre proyectos y lo que
// una persona dejó pedido. Nada de aquí cambia una petición ni decide quién ve un proyecto: eso lo filtra quien llama.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// AutoMergesAcross es AutoMergesOf para una página que junta varios proyectos: una consulta por proyecto. list tiene que ser lo
// que quien mira ya puede ver.
func (s *Service) AutoMergesAcross(ctx context.Context, list []AcrossItem) (map[uuid.UUID]bool, error) {
	byProject := map[uuid.UUID][]Proposal{}
	for _, it := range list {
		byProject[it.Project] = append(byProject[it.Project], it.Proposal)
	}
	out := map[uuid.UUID]bool{}
	for project, items := range byProject {
		waiting, err := s.AutoMergesOf(ctx, store.Project{ID: project}, items)
		if err != nil {
			return nil, err
		}
		for id := range waiting {
			out[id] = true
		}
	}
	return out, nil
}

// Waiting es una unión que alguien dejó pedida y todavía espera.
type Waiting struct {
	Project uuid.UUID
	Number  int
	Title   string
	Version int
	Agent   string // handle del agente que la pidió, si no fue la propia persona
}

// WaitingFor son las uniones que me dejó pedidas, o un agente del que responde, y siguen esperando. Van también las de proyectos
// que ya no vea: quien llama las quita antes de enseñarlas.
func (s *Service) WaitingFor(ctx context.Context, me uuid.UUID) ([]Waiting, error) {
	rows, err := s.q.ListProposalAutoMergesRequestedBy(ctx, me)
	if err != nil {
		return nil, err
	}
	out := make([]Waiting, 0, len(rows))
	for _, r := range rows {
		w := Waiting{Project: r.ProjectID, Number: int(r.Number), Title: r.Title, Version: int(r.Rev)}
		if r.RequestedBy != me {
			w.Agent = r.RequestedHandle
		}
		out = append(out, w)
	}
	return out, nil
}
