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

// Lo que ve y puede cerrar quien administra cuando una importación que no terminó dejó un proyecto en jig que jighub no se
// atreve a borrar (restos.go). Mientras el apunte exista, su plaza cuenta en la cuota de quien la pidió.

// Leftover es un apunte de una importación que ya no va a seguir.
type Leftover struct {
	ImportID    uuid.UUID
	JigdProject string
	Requested   time.Time
	Why         string // por qué no se borró la última vez; vacío: aún no se ha mirado
}

var (
	// ErrNoLeftover: no hay apunte con ese identificador.
	ErrNoLeftover = errors.New("no hay nada apuntado de esa importación")
	// ErrLeftoverBusy: la importación sigue viva o se está deshaciendo ahora mismo.
	ErrLeftoverBusy = errors.New("la importación sigue en marcha o se está deshaciendo ahora: espera y vuelve a mirar")
)

// Leftovers lista lo que quedó apuntado de importaciones que ya no van a seguir, lo más antiguo primero. ctx de mantenimiento.
func Leftovers(ctx context.Context, pool *pgxpool.Pool) ([]Leftover, error) {
	rows, err := pool.Query(ctx, `SELECT w.import_id, w.jigd_project, w.requested_at, w.kept FROM project_import_writes w
		WHERE NOT EXISTS (SELECT 1 FROM project_imports i WHERE i.id = w.import_id AND i.state = ANY($1))
		ORDER BY w.requested_at LIMIT 200`, []string{StAwaitingKey, "queued", "cloning", "importing", "registering", StDone})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Leftover])
}

// ForgetLeftover quita el apunte cuando quien administra ya se ocupó del proyecto en jig (o decide dejarlo). No borra nada de
// jig. La importación, si existe, olvida que allí estaba escrito: al reanudarla lo vuelve a pedir.
func ForgetLeftover(ctx context.Context, pool *pgxpool.Pool, id uuid.UUID) (jigdProject string, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		state, err := q.LockImportState(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows): // la importación ya no existe
		case err != nil:
			return err
		case Live(state) || state == StAwaitingKey || state == StDone:
			return ErrLeftoverBusy
		}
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
		if err := q.ForgetImportJigdDone(ctx, id); err != nil {
			return err
		}
		return q.DropImportWrite(ctx, id)
	})
	return jigdProject, err
}
