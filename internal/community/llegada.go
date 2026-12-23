package community

// Quién acaba de llegar a un proyecto, para avisar a lo de fuera (webhooks.Newcomers).

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// arrivalWindow es lo que puede haber pasado desde lo primero que escribió para que un comentario en ese mismo sitio cuente
// como llegada: quien llegó hace meses y vuelve a comentar donde empezó no es nuevo.
const arrivalWindow = 10 * time.Minute

// JustArrived dice si lo que viewer acaba de escribir o abrir en (kind, key) es lo primero suyo en p, sin rol ni trabajo
// aceptado en él; el agente de quien ya los tiene tampoco es nuevo. opening: acaba de abrir el sujeto.
func (s *Service) JustArrived(ctx context.Context, viewer authz.Actor, p store.Project, kind, key string, opening bool) (bool, error) {
	if viewer.IsAnonymous() {
		return false, nil
	}
	u, err := s.q.GetUser(ctx, viewer.ID)
	if err != nil {
		return false, err
	}
	who := []uuid.UUID{viewer.ID}
	if root := Root(u); root != viewer.ID {
		who = append(who, root)
	}
	rel, err := s.RelationsOf(ctx, viewer, p, kind, key, who)
	if err != nil {
		return false, err
	}
	for _, id := range who {
		if rel.held[id] != RelNone {
			return false, nil
		}
	}
	first, wrote := rel.first[viewer.ID]
	return wrote && first.kind == kind && first.key == key && (opening || time.Since(first.at) < arrivalWindow), nil
}
