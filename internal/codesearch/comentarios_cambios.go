package codesearch

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// La conversación de revisión de los @N de varios proyectos (GET /api/v1/search/change-comments): en jig se revisa después
// de entrar, así que lo discutido sobre un cambio no está en su motivo. No salen los comentarios borrados, sin enviar u
// ocultos por moderación. Gasta hueco y cuota como la búsqueda de discusiones.

// ChangeCommentFound es un comentario (o la descripción) de un @N que tiene lo buscado.
type ChangeCommentFound struct {
	Project                            uuid.UUID
	ID                                 uuid.UUID
	Tx, Role, Author, AuthorKind, Text string
	CreatedAt                          time.Time
}

const changeCommentsSQL = `
SELECT f.project_id, f.id, f.subject_key, f.role, f.author_name, f.author_kind,
       substr(f.body, greatest(strpos(f.folded, $3::text) - 60, 1), 200), f.created_at, count(*) OVER ()
FROM (
  SELECT c.project_id, c.id, c.subject_key, c.role, c.author_name, c.author_kind, c.body, c.created_at,
         translate(lower(c.body), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') AS folded
  FROM conv_comments c
  WHERE c.project_id = ANY($1::uuid[]) AND c.subject_kind = 'land' AND c.deleted_at IS NULL AND c.pending_by IS NULL
    AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
) f
WHERE f.folded LIKE ALL($2::text[])
ORDER BY f.created_at DESC, f.id
LIMIT $4 OFFSET $5`

// SearchChangeComments devuelve hasta limit comentarios a partir del puesto skip y cuántos cumplen (-1 si la página cae pasado
// el final). patterns y first son los de wiki.Terms. Los errores son ErrBusy, ErrQuota, ErrTicketsSlow o el que sea.
func SearchChangeComments(ctx context.Context, db DB, projects []uuid.UUID, patterns []string, first string, skip, limit int) ([]ChangeCommentFound, int, error) {
	if len(projects) == 0 || len(patterns) == 0 {
		return nil, 0, nil
	}
	done, err := turn(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer done()
	wall, cancel := context.WithTimeout(ctx, TicketsWall)
	defer cancel()
	failed := func(err error) ([]ChangeCommentFound, int, error) {
		if ctx.Err() == nil && wall.Err() != nil {
			return nil, 0, ErrTicketsSlow
		}
		return nil, 0, err
	}
	rows, err := db.Query(wall, changeCommentsSQL, projects, patterns, first, limit, skip)
	if err != nil {
		return failed(err)
	}
	defer rows.Close()
	var out []ChangeCommentFound
	total := 0
	for rows.Next() {
		var h ChangeCommentFound
		var n int64
		if err := rows.Scan(&h.Project, &h.ID, &h.Tx, &h.Role, &h.Author, &h.AuthorKind, &h.Text, &h.CreatedAt, &n); err != nil {
			return failed(err)
		}
		total = int(n)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return failed(err)
	}
	if len(out) == 0 && skip > 0 {
		total = -1
	}
	return out, total, nil
}
