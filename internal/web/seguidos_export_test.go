package web

import (
	"context"
	"time"
)

// FollowDigestsForTest deja a las pruebas de web_test correr el resumen semanal con la hora que quieran.
func (s *Server) FollowDigestsForTest(ctx context.Context, now time.Time) (int, error) {
	return s.followDigests(ctx, now)
}
