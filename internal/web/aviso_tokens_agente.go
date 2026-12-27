package web

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/textos"
)

// tokensInherit es la frase que acompaña a dar un rol a un agente de organización con tokens vivos: heredan lo que se le dé,
// también en manos de quien no llega a ello (docs/CUENTAS-Y-PERMISOS.md). project es el proyecto del rol; nil si el rol es de la
// organización o de un equipo. Vacía si no hay nada que avisar.
func (s *Server) tokensInherit(ctx context.Context, project *uuid.UUID, accountIDs ...uuid.UUID) string {
	var names []string
	for _, id := range accountIDs {
		u, err := s.q.GetUser(ctx, id)
		if err != nil || u.Kind != "agent" || u.ResponsibleOrgID == nil {
			continue
		}
		toks, err := s.q.ListTokensOfUser(ctx, u.ID)
		if err != nil {
			continue // es un aviso: el rol ya está dado
		}
		for _, t := range toks {
			if t.ExpiresAt.Time.After(time.Now()) && (project == nil || len(t.ProjectIds) == 0 || slices.Contains(t.ProjectIds, *project)) {
				names = append(names, "@"+u.Handle)
				break
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	return textos.EnjambreAgentesTokensHeredan.T(ctx, strings.Join(names, ", "))
}
