package community

// Proyectos que piden ayuda (ofrecimientos.go: la marca la pone quien mantiene) juntos en un sitio, para quien busca dónde
// ofrecerse. De fábrica, los públicos y listados; quien mira puede sumar lo que ya puede leer.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/labels"
)

// AskingQuery es lo que pide la lista.
type AskingQuery struct {
	Language string // un lenguaje de project_facets; vacío no filtra
	// Readable: además de los públicos y listados, estos, que quien llama ya comprobó que se pueden leer.
	Readable []uuid.UUID
	Viewer   *uuid.UUID // raíz de quien mira (Root); nil sin cuenta
	Limit    int
	Offset   int
}

// AskingProject es un proyecto que pide ayuda.
type AskingProject struct {
	ID            uuid.UUID
	OrgSlug, Slug string
	Description   string
	Languages     []string
	Tasks         int  // issues para empezar libres, para personas o para agentes
	Offered       bool // quien mira ya tiene un ofrecimiento sin decidir
}

// AskingForHelp lista los proyectos que marcaron que buscan ayuda, los que la marcaron hace menos primero, y cuántos cumplen.
// No salen los archivados, los retenidos ni los que bloquearon a quien mira.
func (s *Service) AskingForHelp(ctx context.Context, q AskingQuery) ([]AskingProject, int, error) {
	viewer := uuid.Nil
	if q.Viewer != nil {
		viewer = *q.Viewer
	}
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, o.slug, p.slug, p.description, coalesce(f.languages, '{}'),
		       EXISTS (SELECT 1 FROM help_offers x WHERE x.project_id = p.id AND x.root_id = $1 AND x.status = 'pendiente'),
		       count(*) OVER ()::int
		FROM project_help_wanted h
		JOIN projects p ON p.id = h.project_id
		JOIN organizations o ON o.id = p.org_id
		LEFT JOIN project_facets f ON f.project_id = p.id
		WHERE ((`+listedProject+`) OR p.id = ANY($2))
		  AND p.quarantined_at IS NULL AND p.jigd_doubt_ms IS NULL AND p.archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM project_blocks b WHERE b.project_id = p.id AND b.user_id = $1 AND (b.expires_at IS NULL OR b.expires_at > now()))
		  AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = p.org_id AND ob.user_id = $1)
		  AND ($3::text = '' OR $3::text = ANY(f.languages))
		ORDER BY h.created_at DESC, o.slug, p.slug
		LIMIT $4 OFFSET $5`, viewer, q.Readable, q.Language, q.Limit, q.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []AskingProject
	var ids []uuid.UUID
	total := 0
	for rows.Next() {
		var p AskingProject
		if err := rows.Scan(&p.ID, &p.OrgSlug, &p.Slug, &p.Description, &p.Languages, &p.Offered, &total); err != nil {
			return nil, 0, err
		}
		out, ids = append(out, p), append(ids, p.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(ids) == 0 {
		return out, total, nil
	}
	rows.Close()
	res, err := s.Starters(ctx, StarterQuery{Label: labels.FirstChange, AlsoLabel: labels.AgentReady, Among: ids, Readable: q.Readable, Viewer: q.Viewer})
	if err != nil {
		return nil, 0, err
	}
	free := map[uuid.UUID]int{}
	for _, it := range res.Items {
		free[it.projectID]++
	}
	for i := range out {
		out[i].Tasks = free[out[i].ID]
	}
	return out, total, nil
}
