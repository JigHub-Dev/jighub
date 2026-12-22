package community

// «Proyectos parecidos»: otros proyectos públicos y listados que comparten temas. Lo privado y lo que no pide aparecer no sale.

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

// SimilarProject es un proyecto parecido a otro.
type SimilarProject struct {
	OrgSlug, ProjectSlug, Name, Description string
	Shared                                  int // temas en común
}

// SimilarMax es cuántos se ofrecen.
const SimilarMax = 5

// Similar ordena por temas en común, luego mismo lenguaje principal y luego estrellas.
func (s *Service) Similar(ctx context.Context, projectID uuid.UUID) ([]SimilarProject, error) {
	rows, err := s.pool.Query(rls.Maintenance(ctx, "proyectos parecidos: solo públicos y listados"), `
		SELECT o.slug, p.slug, p.name, p.description,
		       (SELECT count(*) FROM unnest(p.topics) t WHERE t = ANY(me.topics))::int
		FROM projects me
		JOIN projects p ON p.id <> me.id AND p.topics && me.topics
		JOIN organizations o ON o.id = p.org_id
		LEFT JOIN project_facets f ON f.project_id = p.id
		LEFT JOIN project_facets mf ON mf.project_id = me.id
		WHERE me.id = $1 AND p.visibility = 'public' AND p.listed AND p.archived_at IS NULL
		ORDER BY 5 DESC, coalesce(f.languages[1] = mf.languages[1], false) DESC,
		         (SELECT count(*) FROM stars st WHERE st.project_id = p.id) DESC, p.name COLLATE "C", p.id
		LIMIT $2`, projectID, SimilarMax)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SimilarProject])
}
