package web

import (
	"context"
	"errors"

	"jighub/internal/audit"
)

// AnnounceExpiredLimits avisa de los límites de interacción, de proyecto y de organización, que vencieron solos
// (jobs.LimitAnnouncer): el mismo evento y webhook que al quitarlos.
func (s *Server) AnnounceExpiredLimits(ctx context.Context, limit int32) (int, error) {
	n, err := s.com.AnnounceExpiredLimits(ctx, limit)
	m, orgErr := s.com.AnnounceExpiredOrgLimits(ctx, limit)
	// En la misma vuelta se quitan los bloqueos temporales de organización que vencieron.
	lifted, blockErr := s.com.LiftExpiredOrgBlocks(ctx)
	for _, b := range lifted {
		s.audit.Log(ctx, audit.Event{OrgID: &b.OrgID, Action: "moderation.org.block.expired", ResourceKind: "user", ResourceID: b.UserID.String()})
	}
	return n + m + len(lifted), errors.Join(err, orgErr, blockErr)
}
