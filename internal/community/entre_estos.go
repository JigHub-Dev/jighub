package community

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SearchAmong deja, en el orden en que llegan, los proyectos de ids que casan con text: en «organización/proyecto», el
// nombre o la descripción, o como tema exacto. Sin texto devuelve ids tal cual. Quién puede ver cada uno lo decide quien
// llama.
func (s *Service) SearchAmong(ctx context.Context, ids []uuid.UUID, text string) ([]uuid.UUID, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" || len(ids) == 0 {
		return ids, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT p.id FROM projects p JOIN organizations o ON o.id = p.org_id
		WHERE p.id = ANY($1) AND (o.slug || '/' || p.slug ILIKE '%' || $2 || '%' OR p.name ILIKE '%' || $2 || '%'
		      OR p.description ILIKE '%' || $2 || '%' OR $3 = ANY(p.topics))
		ORDER BY array_position($1, p.id)`, ids, likeEscape(text), text)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
