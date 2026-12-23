package issues

// Tomar solo de un plan: quien reparte un issue en tareas puede mandar a sus subagentes a por lo suyo sin que cojan el resto
// de la cola. Solo estrecha lo que se puede tomar; las consultas de la cola son las mismas.

import (
	"context"

	"jighub/internal/conv"
)

// PlanNumbers son los números que cuelgan de #under en este proyecto, él incluido: lo que Taker.Only deja tomar.
func (s *Service) PlanNumbers(ctx context.Context, p conv.Project, under int) (map[int]bool, error) {
	tree, err := s.Tree(ctx, p, under)
	if err != nil {
		return nil, err
	}
	out := map[int]bool{under: true}
	for _, n := range tree.Flat() {
		if n.Project == "" {
			out[n.Number] = true
		}
	}
	return out, nil
}
