package api

import (
	"context"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// allOrNothing hace las escrituras de fn en una sola transacción: entran todas o ninguna. Sin una base que sepa abrirlas
// (dobles de prueba) van sobre Q.
func (a *API) allOrNothing(ctx context.Context, fn func(q store.Querier) error) error {
	db, can := a.d.DB.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !can {
		return fn(a.d.Q)
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return fn(store.New(tx)) })
}
