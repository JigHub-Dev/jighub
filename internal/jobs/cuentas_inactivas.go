package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
)

// InactiveRetirer desactiva las cuentas inactivas si la administración lo encendió (accounts.Service).
type InactiveRetirer interface {
	RetireInactiveAccounts(ctx context.Context, limit int) (int, error)
}

// inactivePerPass es cuántas cuentas desactiva una vuelta; las demás salen en la siguiente.
const inactivePerPass = 100

// RetireInactiveArgs desactiva las cuentas inactivas; lo dispara el reloj cada hora.
type RetireInactiveArgs struct{}

// Kind identifica el trabajo en la cola.
func (RetireInactiveArgs) Kind() string { return "retire_inactive_accounts" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RetireInactiveArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type retireInactiveWorker struct {
	periodicDefaults[RetireInactiveArgs]
	accounts InactiveRetirer
}

func (w *retireInactiveWorker) Work(ctx context.Context, _ *river.Job[RetireInactiveArgs]) error {
	n, err := w.accounts.RetireInactiveAccounts(ctx, inactivePerPass)
	if n > 0 {
		slog.Info("cuentas desactivadas por inactivas", "cuántas", n)
	}
	return err
}

// WithInactiveAccounts activa la desactivación automática de cuentas inactivas.
func WithInactiveAccounts(a InactiveRetirer) Option {
	return func(o *options) { o.inactive = a }
}

func registerInactiveAccountsJob(workers *river.Workers, a InactiveRetirer) *river.PeriodicJob {
	river.AddWorker(workers, &retireInactiveWorker{accounts: a})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return RetireInactiveArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false})
}
