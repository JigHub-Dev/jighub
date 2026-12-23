package conv

import (
	"context"

	"github.com/google/uuid"
)

// OneComment es un comentario de sub tal como lo enseñan las listas (mismas reglas para lo oculto y lo reservado). El
// borrado, el borrador de revisión, el de otro asunto y el que no se ve: ErrNotFound.
func (s *Service) OneComment(ctx context.Context, sub Subject, id uuid.UUID) (FlatComment, error) {
	c, err := s.Comment(ctx, id)
	if err != nil {
		return FlatComment{}, err
	}
	if !own(c, sub) || c.PendingBy != nil || c.DeletedAt.Valid {
		return FlatComment{}, ErrNotFound
	}
	p := Plan{roots: []uuid.UUID{c.ID}, only: map[uuid.UUID]bool{c.ID: true}}
	if c.ThreadID != nil {
		p.roots, p.extra = []uuid.UUID{*c.ThreadID}, []uuid.UUID{c.ID}
	}
	list, err := s.ReadComments(ctx, sub, Viewer{}, p)
	if err != nil {
		return FlatComment{}, err
	}
	if len(list) != 1 {
		return FlatComment{}, ErrNotFound
	}
	return list[0], nil
}
