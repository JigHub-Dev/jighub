package conv

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Description es Load(...).Description para quien mira sin sesión y solo necesita la descripción: no trae el resto de la
// conversación. Va vacía si no se escribió, se borró o está oculta.
func (s *Service) Description(ctx context.Context, sub Subject) (Comment, error) {
	if err := s.subjectOK(sub); err != nil {
		return Comment{}, err
	}
	c, err := s.q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return Comment{}, nil
	}
	if err != nil {
		return Comment{}, err
	}
	if hidden, err := s.IsHidden(ctx, c.ID); err != nil || hidden {
		return Comment{}, err
	}
	return s.comment(ctx, c, s.NewResolver(ctx, sub.Project, c.Body), nil, Viewer{}), nil
}
