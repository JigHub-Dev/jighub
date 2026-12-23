package community

// «Busca ayuda»: un proyecto público y listado con tareas para empezar libres. No se marca a mano ni se guarda: sale de las
// mismas issues y con las mismas reglas que «Para empezar» (paraempezar.go), así que desaparece en cuanto no queda ninguna
// libre, o el proyecto se esconde o pasa a privado.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/labels"
)

// HelpWanted dice cuántas tareas para empezar (para personas o para agentes) tiene libres cada uno de esos proyectos. Los que
// no tienen, no son públicos o no piden aparecer no salen en el mapa. viewer es la raíz de quien mira (Root), o nil.
func (s *Service) HelpWanted(ctx context.Context, ids []uuid.UUID, viewer *uuid.UUID) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	if len(ids) == 0 {
		return out, nil
	}
	res, err := s.Starters(ctx, StarterQuery{Label: labels.FirstChange, AlsoLabel: labels.AgentReady, Among: ids, Viewer: viewer})
	if err != nil {
		return nil, err
	}
	for _, it := range res.Items {
		out[it.projectID]++
	}
	return out, nil
}
