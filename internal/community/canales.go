package community

// Lo que leen los canales Atom de discusiones (web/canales.go).

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// FeedPost es una discusión a la vista, para un canal Atom.
type FeedPost struct {
	ProjectID      uuid.UUID
	Number         int32
	Title          string
	Author         string
	Category       string
	Announcement   bool // su categoría es de anuncios
	CreatedAt      time.Time
	LastActivityAt time.Time
}

// FeedPosts son las discusiones no ocultas de esos proyectos con las discusiones encendidas, de la más nueva a la más vieja.
// category es el identificador de una categoría ("": todas); announcements deja solo las de categorías de anuncios. Quién
// puede ver los proyectos lo decide quien llama.
func (s *Service) FeedPosts(ctx context.Context, projects []uuid.UUID, category string, announcements bool, limit int) ([]FeedPost, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d.project_id, d.number, d.title, d.author_name, c.name, c.kind = 'anuncio', d.created_at, d.last_activity_at
		FROM discussions d
		JOIN discussion_categories c ON c.id = d.category_id
		JOIN projects p ON p.id = d.project_id AND p.discussions_on
		WHERE d.project_id = ANY($1) AND NOT d.hidden
		  AND ($2::text = '' OR c.slug = $2::text) AND (NOT $3::boolean OR c.kind = 'anuncio')
		ORDER BY d.created_at DESC, d.project_id, d.number DESC LIMIT $4`, projects, category, announcements, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FeedPost, error) {
		var p FeedPost
		err := r.Scan(&p.ProjectID, &p.Number, &p.Title, &p.Author, &p.Category, &p.Announcement, &p.CreatedAt, &p.LastActivityAt)
		return p, err
	})
}
