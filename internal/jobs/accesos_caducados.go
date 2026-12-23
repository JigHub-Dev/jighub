package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
)

// AccessExpirer retira los accesos a proyectos cuya fecha ya pasó (accounts.Service).
type AccessExpirer interface {
	RetireExpiredAccess(ctx context.Context, limit int32) (int, error)
}

// LimitAnnouncer avisa de los límites de interacción que vencieron solos (web.Server). Va en la misma vuelta que los accesos.
type LimitAnnouncer interface {
	AnnounceExpiredLimits(ctx context.Context, limit int32) (int, error)
}

// WithLimitExpiry activa el aviso de los límites vencidos; corre con la retirada de accesos (WithAccessExpiry).
func WithLimitExpiry(l LimitAnnouncer) Option { return func(o *options) { o.limits = l } }

// expiredPerPass es cuántos accesos vencidos retira una vuelta; los demás salen en la siguiente.
const expiredPerPass = 200

// RetireAccessArgs retira los accesos vencidos (docs/diseno/accesos-con-caducidad.md); lo dispara el reloj cada minuto. Ya no
// valían desde su fecha: esto borra la fila y corta lo que se apoyaba en ella.
type RetireAccessArgs struct{}

// Kind identifica el trabajo en la cola.
func (RetireAccessArgs) Kind() string { return "retire_access" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RetireAccessArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type retireAccessWorker struct {
	periodicDefaults[RetireAccessArgs]
	accounts AccessExpirer
	limits   LimitAnnouncer
}

func (w *retireAccessWorker) Work(ctx context.Context, _ *river.Job[RetireAccessArgs]) error {
	n, err := w.accounts.RetireExpiredAccess(ctx, expiredPerPass)
	if n > 0 {
		slog.Info("accesos a proyectos que caducaron", "cuántos", n)
	}
	if w.limits != nil {
		if _, lerr := w.limits.AnnounceExpiredLimits(ctx, expiredPerPass); lerr != nil {
			err = errors.Join(err, lerr)
		}
	}
	return err
}

// WithAccessExpiry activa la retirada de los accesos vencidos.
func WithAccessExpiry(a AccessExpirer) Option { return func(o *options) { o.access = a } }

func registerAccessExpiry(workers *river.Workers, a AccessExpirer, l LimitAnnouncer) *river.PeriodicJob {
	river.AddWorker(workers, &retireAccessWorker{accounts: a, limits: l})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return RetireAccessArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
