package espacio

import "context"

// Miradas da las miradas de Watch de una en una.
func (s *Service) Miradas() func(ctx context.Context, tells bool) error {
	last := looked{}
	return func(ctx context.Context, tells bool) error { return s.lookUploads(ctx, tells, &last) }
}
