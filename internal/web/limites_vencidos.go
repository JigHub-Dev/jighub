package web

import (
	"context"
	"errors"
)

// AnnounceExpiredLimits avisa de los límites de interacción, de proyecto y de organización, que vencieron solos
// (jobs.LimitAnnouncer): el mismo evento y webhook que al quitarlos.
func (s *Server) AnnounceExpiredLimits(ctx context.Context, limit int32) (int, error) {
	n, err := s.com.AnnounceExpiredLimits(ctx, limit)
	m, orgErr := s.com.AnnounceExpiredOrgLimits(ctx, limit)
	return n + m, errors.Join(err, orgErr)
}
