package web

import (
	"context"

	"jighub/internal/card"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// RedCardsForTest dice si la tarjeta del proyecto y la de su organización salen en rojo.
func (s *Server) RedCardsForTest(ctx context.Context, org store.Organization, p store.Project) (bool, bool, error) {
	one, err := s.projectCardData(ctx, vbase.ProjectRef{Org: org, Project: p})
	if err != nil {
		return false, false, err
	}
	all, err := s.orgCardData(ctx, org, []store.Project{p})
	return one.Kind == card.KindRed, all.Kind == card.KindRed, err
}
