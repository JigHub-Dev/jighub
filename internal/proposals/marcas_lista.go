package proposals

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// ListMark es la marca de una propuesta abierta en la lista: cómo quedaron sus comprobaciones la última vez que se calcularon
// (la página de la propuesta, cada avance del tronco y cada cambio de su tronco corto). "" es que no hay nada que decir.
type ListMark string

const (
	MarkClash   ListMark = "choca"     // ya no entra limpia en el tronco
	MarkRed     ListMark = "rojo"      // la verificación previa falló
	MarkPending ListMark = "pendiente" // la verificación previa no ha terminado
	MarkGreen   ListMark = "verde"     // la verificación previa pasó
)

// listMark elige la marca entre los estados por nombre de comprobación; lo que impide unir va primero.
func listMark(states map[string]string) ListMark {
	switch {
	case states["aplica"] == "fail":
		return MarkClash
	case states["verde"] == "fail":
		return MarkRed
	case states["verde"] == "pending":
		return MarkPending
	case states["verde"] == "ok":
		return MarkGreen
	}
	return ""
}

// ListMarks devuelve las marcas de las propuestas abiertas de list, en una sola consulta y sin preguntar a jig.
func (s *Service) ListMarks(ctx context.Context, p store.Project, list []Proposal) (map[uuid.UUID]ListMark, error) {
	ids := make([]uuid.UUID, 0, len(list))
	for _, pr := range list {
		if pr.State == StateOpen && !pr.Draft {
			ids = append(ids, pr.ID)
		}
	}
	out := map[uuid.UUID]ListMark{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q.ListProposalListChecks(ctx, store.ListProposalListChecksParams{ProjectID: p.ID, Ids: ids})
	if err != nil {
		return nil, err
	}
	states := map[uuid.UUID]map[string]string{}
	for _, r := range rows {
		if states[r.ProposalID] == nil {
			states[r.ProposalID] = map[string]string{}
		}
		states[r.ProposalID][r.Name] = r.State
	}
	for id, st := range states {
		if m := listMark(st); m != "" {
			out[id] = m
		}
	}
	return out, nil
}

// ListMarksAcross es ListMarks para una página que junta varios proyectos: una consulta por proyecto. list tiene que ser lo
// que quien mira ya puede ver.
func (s *Service) ListMarksAcross(ctx context.Context, list []AcrossItem) (map[uuid.UUID]ListMark, error) {
	byProject := map[uuid.UUID][]Proposal{}
	for _, it := range list {
		byProject[it.Project] = append(byProject[it.Project], it.Proposal)
	}
	out := map[uuid.UUID]ListMark{}
	for project, items := range byProject {
		marks, err := s.ListMarks(ctx, store.Project{ID: project}, items)
		if err != nil {
			return nil, err
		}
		for id, m := range marks {
			out[id] = m
		}
	}
	return out, nil
}

// recheck vuelve a calcular las comprobaciones de una propuesta cuyo tronco corto cambió (la verificación terminó o falló), para
// que la lista no se quede con lo anterior. Sin sitio o sin jig se queda lo que había.
func (s *Service) recheck(ctx context.Context, p store.Project, number int) {
	if pr, err := s.Get(ctx, p, number); err == nil && pr.State == StateOpen && !pr.Draft {
		if cs, err := s.Checks(ctx, p, pr); err == nil {
			s.tellBroken(ctx, p, pr, cs)
		}
	}
}
