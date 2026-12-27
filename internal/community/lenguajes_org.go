package community

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
)

// LanguagesMax es cuántos lenguajes enseña la página de una organización.
const LanguagesMax = 5

// LanguagesAmong son los lenguajes que más se repiten entre los proyectos dados (project_facets), a igualdad por orden
// alfabético. Qué proyectos puede ver quien mira lo decide quien llama.
func (s *Service) LanguagesAmong(ctx context.Context, ids []uuid.UUID) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		SELECT l FROM project_facets f CROSS JOIN LATERAL unnest(f.languages) AS l
		WHERE f.project_id = ANY($1)
		GROUP BY l ORDER BY count(*) DESC, l LIMIT $2`, ids, LanguagesMax)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
