package codesearch

// La lista de discusiones de UN proyecto (web y API) cuando lo escrito en la caja lleva filtros: es la misma búsqueda que la
// de varios proyectos (discusiones.go) con las filas en la forma de ListDiscussions, para que la lista las pinte igual.

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// DiscussionParams es lo que una lista trae aparte de la caja (sus chips o sus parámetros). Manda sobre lo mismo escrito.
type DiscussionParams struct {
	State, Answered, Author, Category, Label, Reason string
	HideAgents, ByVotes                              bool
}

// Apply suma los chips o parámetros a lo escrito. Lo vacío no cambia nada.
func (f *DiscussionFilter) Apply(p DiscussionParams) {
	if p.State != "" {
		f.State = p.State
	}
	if p.Answered != "" {
		f.Answered = p.Answered
	}
	if p.Author != "" {
		f.Author, f.Authors = p.Author, nil
	}
	if p.Category != "" {
		f.Categories = []string{p.Category}
	}
	if p.Label != "" {
		f.LabelGroups = append(f.LabelGroups, p.Label)
	}
	if p.Reason != "" {
		f.Reason = p.Reason
	}
	f.HideAgents = f.HideAgents || p.HideAgents
	if p.ByVotes {
		f.Sort = "votos"
	}
}

const projectRowsSQL = `
SELECT d.id, d.number, d.title, d.author_id, d.author_name, d.state, d.locked, d.pinned, d.hidden, d.created_at, d.last_activity_at,
       d.poll, d.converted_issue, d.close_reason, d.duplicate_of, c.slug, c.name, c.kind,
       (SELECT count(*) FROM discussion_votes v WHERE v.target_id = d.id)::int
FROM discussions d JOIN discussion_categories c ON c.id = d.category_id
WHERE d.project_id = $1 AND d.number = ANY($2::int[])`

// ProjectDiscussions busca en un proyecto: hasta limit filas a partir del puesto skip, en el orden de la búsqueda, y cuántas
// cumplen (-1 si la página cae pasado el final). Las ocultas no salen. Los errores son los de Discussions.
func ProjectDiscussions(ctx context.Context, db DB, project uuid.UUID, f DiscussionFilter, skip, limit int) ([]store.ListDiscussionsRow, int, error) {
	found, total, err := Discussions(ctx, db, []uuid.UUID{project}, f, skip, limit)
	if err != nil || len(found) == 0 {
		return nil, total, err
	}
	numbers := make([]int32, len(found))
	for i, h := range found {
		numbers[i] = int32(h.Number)
	}
	rows, err := db.Query(ctx, projectRowsSQL, project, numbers)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	byNumber := map[int32]store.ListDiscussionsRow{}
	for rows.Next() {
		d := store.ListDiscussionsRow{ProjectID: project}
		if err := rows.Scan(&d.ID, &d.Number, &d.Title, &d.AuthorID, &d.AuthorName, &d.State, &d.Locked, &d.Pinned, &d.Hidden,
			&d.CreatedAt, &d.LastActivityAt, &d.Poll, &d.ConvertedIssue, &d.CloseReason, &d.DuplicateOf,
			&d.CategorySlug, &d.CategoryName, &d.CategoryKind, &d.Votes); err != nil {
			return nil, 0, err
		}
		byNumber[d.Number] = d
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]store.ListDiscussionsRow, 0, len(found))
	for _, h := range found {
		d, ok := byNumber[int32(h.Number)]
		if !ok { // se borró o se trasladó entre las dos lecturas
			continue
		}
		d.Snippet = strings.TrimSpace(h.Snippet)
		d.Answered = h.Answered != nil && *h.Answered
		out = append(out, d)
	}
	return out, total, nil
}
