package web

import "context"

// RemindPendingReviews es el trabajo del reloj que recuerda las revisiones pendientes (jobs.ReviewReminder).
func (s *Server) RemindPendingReviews(ctx context.Context) (int, error) {
	return s.props.RemindPendingReviews(ctx)
}

// SweepStaleDiscussions va en el mismo trabajo del reloj: avisa y cierra las discusiones paradas de los proyectos que
// encendieron ese cierre aunque nadie abra su lista (jobs.ReviewReminder). Las propuestas paradas no: su cierre viene
// encendido y solo se repasan al abrir la lista.
func (s *Server) SweepStaleDiscussions(ctx context.Context) error {
	return s.com.SweepAllInactive(ctx, s.conv)
}
