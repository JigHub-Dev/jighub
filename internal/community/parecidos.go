package community

// «Proyectos parecidos»: otros proyectos públicos y listados que comparten temas. Lo privado, lo que no pide aparecer, lo
// que está en cuarentena y lo que está en duda con jig no salen.

import (
	"cmp"
	"context"
	"slices"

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

// similarPool es cuántos candidatos se miran para ordenar por lo que se mueve.
const similarPool = 100

// Similar ordena por temas en común, luego mismo lenguaje principal, luego personas distintas con trabajo en verde esta
// semana y, solo para desempatar, estrellas.
func (s *Service) Similar(ctx context.Context, projectID uuid.UUID) ([]SimilarProject, error) {
	rows, err := s.pool.Query(rls.Maintenance(ctx, "proyectos parecidos: solo públicos y listados"), `
		SELECT o.slug, p.slug, p.name, p.description,
		       (SELECT count(*) FROM unnest(p.topics) t WHERE t = ANY(me.topics))::int,
		       coalesce(f.languages[1] = mf.languages[1], false), p.id
		FROM projects me
		JOIN projects p ON p.id <> me.id AND p.topics && me.topics
		JOIN organizations o ON o.id = p.org_id
		LEFT JOIN project_facets f ON f.project_id = p.id
		LEFT JOIN project_facets mf ON mf.project_id = me.id
		WHERE me.id = $1 AND p.visibility = 'public' AND p.listed AND p.archived_at IS NULL
		  AND p.quarantined_at IS NULL AND p.jigd_doubt_ms IS NULL
		ORDER BY 5 DESC, 6 DESC,
		         (SELECT count(*) FROM stars st WHERE st.project_id = p.id) DESC, p.name COLLATE "C", p.id
		LIMIT $2`, projectID, similarPool)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		OrgSlug, ProjectSlug, Name, Description string
		Shared                                  int
		SameLanguage                            bool
		ID                                      uuid.UUID
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(found))
	for i, c := range found {
		ids[i] = c.ID
	}
	week, err := s.WeekOf(rls.Maintenance(ctx, "proyectos parecidos: actividad verificada de proyectos públicos"), ids)
	if err != nil {
		return nil, err
	}
	lang := func(c candidate) int {
		if c.SameLanguage {
			return 1
		}
		return 0
	}
	// Estable: lo que empata aquí conserva el orden de la consulta (estrellas, nombre).
	slices.SortStableFunc(found, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.Shared, a.Shared), cmp.Compare(lang(b), lang(a)), cmp.Compare(week[b.ID].People, week[a.ID].People))
	})
	var out []SimilarProject
	for _, c := range found[:min(len(found), SimilarMax)] {
		out = append(out, SimilarProject{OrgSlug: c.OrgSlug, ProjectSlug: c.ProjectSlug, Name: c.Name, Description: c.Description, Shared: c.Shared})
	}
	return out, nil
}
