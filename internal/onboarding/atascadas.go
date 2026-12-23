package onboarding

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/store"
)

// Lo que ve y puede cerrar quien administra cuando un alta que no terminó dejó un proyecto en jig que jighub no se atreve a
// borrar (restos.go). Mientras el apunte exista, su plaza cuenta en la cuota de quien la pidió.

// Leftover es un apunte de un alta que ya no va a seguir.
type Leftover struct {
	ImportID    uuid.UUID
	JigdProject string
	Requested   time.Time
	Why         string // por qué no se borró la última vez; vacío: aún no se ha mirado
}

var (
	// ErrNoLeftover: no hay apunte con ese identificador.
	ErrNoLeftover = errors.New("no hay nada apuntado con ese identificador")
	// ErrLeftoverBusy: el alta sigue en marcha o se está deshaciendo ahora mismo.
	ErrLeftoverBusy = errors.New("el alta sigue en marcha o se está deshaciendo ahora: espera y vuelve a mirar")
)

// Leftovers lista lo que quedó apuntado de altas que ya no van a seguir, lo más antiguo primero. ctx de mantenimiento.
func Leftovers(ctx context.Context, pool *pgxpool.Pool) ([]Leftover, error) {
	rows, err := pool.Query(ctx, `SELECT import_id, jigd_project, requested_at, kept FROM project_import_writes
		ORDER BY requested_at LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Leftover])
}

// ForgetLeftover quita el apunte cuando quien administra ya se ocupó del proyecto en jig (o decide dejarlo). No borra nada de
// jig.
func ForgetLeftover(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID) (jigdProject string, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		w, err := q.ClaimImportWrite(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err := q.GetImportWrite(ctx, id); errors.Is(err, pgx.ErrNoRows) {
				return ErrNoLeftover
			} else if err != nil {
				return err
			}
			return ErrLeftoverBusy
		}
		if err != nil {
			return err
		}
		jigdProject = w.JigdProject
		return q.DropImportWrite(ctx, id)
	})
	return jigdProject, err
}
