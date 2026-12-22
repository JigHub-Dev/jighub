package conv

import "context"

// guard pregunta al tipo del sujeto si actor puede editar lo suyo o, con rewrite, cambiar la descripción (Kind.Guard). El
// comentario nuevo lo frena checkLocked, y borrar un comentario propio se puede siempre.
func (s *Service) guard(ctx context.Context, sub Subject, actor Actor, rewrite bool) error {
	k, ok := s.KindOf(sub.Kind)
	if !ok || k.Guard == nil {
		return nil
	}
	return k.Guard(ctx, sub, actor, rewrite)
}
