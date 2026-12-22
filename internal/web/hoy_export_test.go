package web

import (
	"context"
	"time"
)

// DayDigestsForTest deja a las pruebas de web_test preparar el correo del día con la hora que quieran.
func (s *Server) DayDigestsForTest(ctx context.Context, now time.Time) (int, error) {
	return s.dailyDigests(ctx, now)
}
