package boards

// Ítems archivados y lo que hacen las automatizaciones en un tablero (internal/automations).

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
)

// MaxArchivedListed es cuántos archivados enseña la página de ajustes del tablero.
const MaxArchivedListed = 100

// Archived es un issue archivado en un tablero.
type Archived struct {
	ItemID    uuid.UUID
	ProjectID uuid.UUID
	Project   string // slug
	Number    int
	Title     string
	At        time.Time
}

// Archived devuelve los últimos archivados de los proyectos que readable deja ver.
func (s *Service) Archived(ctx context.Context, b Board, readable func(uuid.UUID) bool) ([]Archived, error) {
	rows, err := s.pool.Query(ctx, `SELECT bi.id, p.id, p.slug, i.number, i.title, bi.archived_at
FROM board_items bi
JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
JOIN projects p ON p.id = bi.project_id
WHERE bi.board_id = $1 AND bi.archived_at IS NOT NULL AND NOT p.issues_off ORDER BY bi.archived_at DESC, bi.id LIMIT $2`, b.ID, MaxArchivedListed)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Archived])
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, a := range all {
		if readable(a.ProjectID) {
			out = append(out, a)
		}
	}
	return out, nil
}

// Archive saca el issue de las vistas del tablero sin borrar sus valores. Si no está, no hace nada.
func (s *Service) Archive(ctx context.Context, b Board, projectID uuid.UUID, number int) error {
	if err := s.open(b); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE board_items SET archived_at = now()
WHERE board_id = $1 AND project_id = $2 AND issue_number = $3 AND archived_at IS NULL`, b.ID, projectID, number)
	if err == nil && tag.RowsAffected() > 0 {
		s.touch(ctx, b)
	}
	return err
}

// Unarchive devuelve un ítem archivado a las vistas.
func (s *Service) Unarchive(ctx context.Context, b Board, itemID uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE board_items SET archived_at = NULL WHERE board_id = $1 AND id = $2 AND archived_at IS NOT NULL`, b.ID, itemID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrItem
	}
	s.touch(ctx, b)
	return nil
}

func (s *Service) unarchive(ctx context.Context, itemID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE board_items SET archived_at = NULL WHERE id = $1 AND archived_at IS NOT NULL`, itemID)
	return err
}

// restore desarchiva el ítem de un issue; ErrAlready si ya estaba a la vista.
func (s *Service) restore(ctx context.Context, boardID, projectID uuid.UUID, number int) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `UPDATE board_items SET archived_at = NULL
WHERE board_id = $1 AND project_id = $2 AND issue_number = $3 AND archived_at IS NOT NULL RETURNING id`, boardID, projectID, number).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrAlready
	}
	return id, err
}

// PutInColumn deja el issue en la opción de un campo de selección, añadiéndolo o desarchivándolo si hace falta.
func (s *Service) PutInColumn(ctx context.Context, b Board, projectID uuid.UUID, number int, fieldID, optionID uuid.UUID, actor conv.Actor) error {
	item, err := s.AddIssue(ctx, b, projectID, number, actor)
	if errors.Is(err, ErrAlready) {
		err = s.pool.QueryRow(ctx, `SELECT id FROM board_items WHERE board_id = $1 AND project_id = $2 AND issue_number = $3`,
			b.ID, projectID, number).Scan(&item)
	}
	if err != nil {
		return err
	}
	if err := s.SetValue(ctx, b, item, fieldID, optionID.String(), actor.Name); err != nil {
		return err
	}
	s.touch(ctx, b)
	return nil
}
