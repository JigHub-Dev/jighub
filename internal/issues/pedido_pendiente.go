package issues

// Lo que a un pedido le queda por resolver aunque sus tareas estén cerradas: un reparo abierto en un cambio puesto, o una
// propuesta que dice arreglar una de ellas y sigue sin unir. Las dos cosas las ve quien lee su proyecto, igual que en la lista
// de revisiones y en la de propuestas.

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// PedidoProposal es una propuesta abierta y lista, sin unir, que dice arreglar tareas del pedido.
type PedidoProposal struct {
	ProjectID uuid.UUID
	Project   string // slug; vacío si es el del pedido
	Number    int
	Title     string      // texto ajeno; tapado para quien no es miembro
	Tasks     []PedidoRef // las que dice arreglar
}

// pedidoPending marca los cambios en pie que tienen un reparo abierto y devuelve las propuestas sin unir que dicen arreglar
// alguna de refs. De un proyecto que quien mira no lee no sale nada.
func (s *Service) pedidoPending(ctx context.Context, p conv.Project, refs []PedidoRef, projects map[uuid.UUID]conv.Project,
	changes []PedidoChange) ([]PedidoProposal, error) {
	in := store.PedidoPendingParams{}
	var numbers []string
	for id := range projects {
		if conv.CanRead(ctx, p.ID, id) {
			in.ProjectIds = append(in.ProjectIds, id)
		}
	}
	for _, r := range refs {
		if n := strconv.Itoa(r.Number); !slices.Contains(numbers, n) {
			numbers = append(numbers, n)
		}
	}
	in.Mentions = "#0*(" + strings.Join(numbers, "|") + ")([^0-9]|$)"
	for _, c := range changes {
		if c.Standing() {
			in.ChangeProjects, in.Txs = append(in.ChangeProjects, c.Project.ID), append(in.Txs, int64(c.Tx))
		}
	}
	rows, err := s.q.PedidoPending(ctx, in)
	if err != nil {
		return nil, err
	}
	old := map[uuid.UUID]Antes{}
	var out []PedidoProposal
	for _, row := range rows {
		if row.Proposal == 0 {
			for i := range changes {
				c := &changes[i]
				c.Concern = c.Concern || c.Standing() && c.Project.ID == row.ProjectID && int64(c.Tx) == row.Tx
			}
			continue
		}
		pr := projects[row.ProjectID]
		text := row.Title + "\n\n" + row.Body
		was, had := old[pr.ID]
		if !had {
			if was, err = s.formerNames(ctx, pr, text); err != nil {
				return nil, err
			}
			old[pr.ID] = was
		}
		x := PedidoProposal{ProjectID: pr.ID, Number: int(row.Proposal), Title: tapado.Para(ctx, pr.ID, row.Title)}
		if pr.ID != p.ID {
			x.Project = pr.Slug
		}
		for _, m := range Mentions(text, pr.Slug, pr.OrgSlug, was) {
			k := slices.IndexFunc(refs, func(r PedidoRef) bool { return r.ProjectID == pr.ID && r.Number == m.Number })
			if m.Fixes && m.Project == "" && k >= 0 {
				x.Tasks = append(x.Tasks, refs[k])
			}
		}
		if len(x.Tasks) > 0 {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b PedidoProposal) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Number, b.Number))
	})
	return out, nil
}
