package community

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Búsqueda global: discusiones y temas (docs/COMUNIDAD-WEB.md, «Búsqueda global»). Proyectos, personas y organizaciones se buscan
// en explore.go y en la capa web.

// DiscussionHit es una discusión que coincide con el texto buscado.
type DiscussionHit struct {
	OrgSlug, ProjectSlug    string
	Number                  int
	Title, Category, Author string
	Snippet                 string // un tramo del texto, solo cuando el título no coincide y sí el texto
	At                      time.Time
}

// SearchDiscussions busca en el título, en el texto (la descripción) y en las respuestas de las discusiones de los proyectos
// dados. El llamador manda solo proyectos que quien mira puede leer y que son públicos; aquí se descartan además las
// discusiones ocultas por moderación, las de proyectos con las discusiones apagadas y las de cuentas que quien mira bloqueó
// (su responsable cuenta: se bloquea al responsable y a todos sus agentes). Un texto oculto o borrado no coincide.
// viewer es la raíz de quien mira (Root), o nil sin sesión. Devuelve hasta limit y cuántas coinciden en total.
//
// Ordena primero por dónde coincide (título igual, título que empieza, título que contiene, solo el texto) y luego por la
// actividad más reciente.
func (s *Service) SearchDiscussions(ctx context.Context, projectIDs []uuid.UUID, viewer *uuid.UUID, text string, limit int) ([]DiscussionHit, int, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(projectIDs) == 0 {
		return nil, 0, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.slug, p.slug, d.number, d.title, c.name, d.author_name, d.last_activity_at,
		       CASE WHEN d.title ILIKE '%' || $2 || '%' OR b.body IS NULL THEN ''
		            ELSE substr(b.body, greatest(strpos(lower(b.body), lower($3::text)) - 60, 1), 200) END,
		       count(*) OVER ()
		FROM discussions d
		JOIN discussion_categories c ON c.id = d.category_id
		JOIN projects p ON p.id = d.project_id
		JOIN organizations o ON o.id = p.org_id
		LEFT JOIN LATERAL (
		    SELECT cc.body FROM conv_comments cc
		    WHERE cc.project_id = d.project_id AND cc.subject_kind = 'discussion' AND cc.subject_key = (SELECT d.number::text)
		      AND cc.pending_by IS NULL AND cc.deleted_at IS NULL AND cc.body ILIKE '%' || $2 || '%'
		      AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = cc.id AND m.kind = 'hidden')
		    ORDER BY (cc.role = 'description') DESC, cc.created_at, cc.id
		    LIMIT 1
		) b ON true
		WHERE d.project_id = ANY($1) AND p.visibility = 'public' AND p.discussions_on AND NOT d.hidden
		  AND (d.title ILIKE '%' || $2 || '%' OR b.body IS NOT NULL)
		  AND ($4::uuid IS NULL OR NOT EXISTS (
		        SELECT 1 FROM users a JOIN user_blocks ub ON ub.blocked_id = coalesce(a.responsible_user_id, a.id)
		        WHERE a.id = d.author_id AND ub.blocker_id = $4::uuid))
		ORDER BY (CASE WHEN lower(d.title) = lower($3::text) THEN 0
		               WHEN d.title ILIKE $2 || '%' THEN 1
		               WHEN d.title ILIKE '%' || $2 || '%' THEN 2 ELSE 3 END),
		         d.last_activity_at DESC, d.number DESC
		LIMIT $5`, projectIDs, likeEscape(text), text, viewer, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []DiscussionHit
	total := 0
	for rows.Next() {
		var h DiscussionHit
		var snippet string
		if err := rows.Scan(&h.OrgSlug, &h.ProjectSlug, &h.Number, &h.Title, &h.Category, &h.Author, &h.At, &snippet, &total); err != nil {
			return nil, 0, err
		}
		h.Snippet = tidySnippet(snippet)
		out = append(out, h)
	}
	return out, total, rows.Err()
}

// tidySnippet deja un tramo de texto en una sola línea.
func tidySnippet(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

// SearchTopics busca temas de los proyectos públicos y listados cuyo nombre contiene el texto, con cuántos proyectos los usan.
// Primero el tema igual al texto, luego los que empiezan por él y los de más organizaciones distintas.
func (s *Service) SearchTopics(ctx context.Context, text string, limit int) ([]TopicCount, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t, count(*)::int FROM projects p, unnest(p.topics) AS t
		WHERE `+listedProject+` AND t ILIKE '%' || $1 || '%'
		GROUP BY t ORDER BY (t = $2) DESC, (t ILIKE $1 || '%') DESC, count(DISTINCT p.org_id) DESC, count(*) DESC, t LIMIT $3`, likeEscape(text), text, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicCount
	for rows.Next() {
		var t TopicCount
		if err := rows.Scan(&t.Topic, &t.N); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
