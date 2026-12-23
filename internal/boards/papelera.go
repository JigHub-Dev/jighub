package boards

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// discard borra con del en una transacción; lo que quita un agente queda antes en la papelera del tablero.
func (s *Service) discard(ctx context.Context, b Board, by authz.Actor, kind papelera.Kind, id uuid.UUID, del func(context.Context, *store.Queries) error) error {
	return papelera.Delete(ctx, s.pool, by, papelera.What{Kind: kind, ID: id, Org: b.OrgID, Board: b.ID}, func(ctx context.Context, tx pgx.Tx) error {
		return del(ctx, store.New(tx))
	})
}

func trashOf(b Board) papelera.Scope { return papelera.Scope{Org: b.OrgID, Board: b.ID} }

// Trash es lo que los agentes quitaron del tablero y se puede restaurar.
func (s *Service) Trash(ctx context.Context, b Board) ([]papelera.Entry, error) {
	return papelera.List(ctx, s.pool, trashOf(b))
}

// TrashEntry es una entrada de la papelera del tablero.
func (s *Service) TrashEntry(ctx context.Context, b Board, id uuid.UUID) (papelera.Entry, error) {
	return papelera.Get(ctx, s.pool, trashOf(b), id)
}

// RestoreTrash devuelve al tablero una cosa de su papelera.
func (s *Service) RestoreTrash(ctx context.Context, b Board, id uuid.UUID) (papelera.Entry, error) {
	if err := s.open(b); err != nil {
		return papelera.Entry{}, err
	}
	e, err := papelera.Restore(ctx, s.pool, trashOf(b), id)
	if err == nil {
		s.touch(ctx, b)
	}
	return e, err
}

// PurgeTrash elimina para siempre una cosa de la papelera del tablero; a un agente, papelera.ErrPeople.
func (s *Service) PurgeTrash(ctx context.Context, b Board, by authz.Actor, id uuid.UUID) error {
	_, err := papelera.Purge(ctx, s.pool, trashOf(b), id, by)
	return err
}
