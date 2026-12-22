package conv

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/store"
)

// Tx corre f en una transacción, con la conexión para SQL propio y un Querier ligado a ella. Para los módulos que se apoyan en
// conv y no tienen pool propio (internal/labels).
func (s *Service) Tx(ctx context.Context, f func(ctx context.Context, tx pgx.Tx, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	q := store.New(tx)
	if err := guarded(in, q); err != nil {
		return err
	}
	if err := f(in, tx, q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Pool es el pool con el que se creó el servicio (nil en las pruebas que no lo necesitan).
func (s *Service) Pool() *pgxpool.Pool { return s.pool }
