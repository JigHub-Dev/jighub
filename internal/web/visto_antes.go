package web

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// descriptionNow es el texto de la descripción guardada ("" si no hay).
func (s *Server) descriptionNow(ctx context.Context, sub conv.Subject) (string, error) {
	body, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return body, err
}
