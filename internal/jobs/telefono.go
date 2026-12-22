package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/candado"
	"jighub/internal/push"
)

// SendPushArgs reparte los avisos al teléfono pendientes. Corre cada 20 segundos; a cada dispositivo, un envío por minuto
// como mucho.
type SendPushArgs struct{}

// Kind identifica el trabajo en la cola.
func (SendPushArgs) Kind() string { return "send_push" }

// InsertOpts: la cola de los avisos (una cola propia no cabe en el pool).
func (SendPushArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueNotices) }

// tandaPush es lo que dura una pasada; a quien no le llegue el turno le toca en la siguiente.
const tandaPush = time.Minute

// WithPush activa los avisos en el teléfono (JIGHUB_PUSH). Con nil no hace nada.
func WithPush(s *push.Service) Option { return func(o *options) { o.push = s } }

type sendPushWorker struct {
	periodicDefaults[SendPushArgs]
	s    *push.Service
	pool *pgxpool.Pool
}

// Timeout da margen sobre la tanda: con el del cliente, River la cortaría y la contaría como fallo.
func (*sendPushWorker) Timeout(*river.Job[SendPushArgs]) time.Duration {
	return tandaPush + time.Minute
}

// Work hace una pasada, salvo que ya haya otra en marcha en otra réplica: las dos enviarían lo mismo.
func (w *sendPushWorker) Work(ctx context.Context, _ *river.Job[SendPushArgs]) error {
	return candado.ASolas(ctx, w.pool, "jighub:push", func(ctx context.Context) error {
		tanda, cancel := context.WithTimeout(ctx, tandaPush)
		defer cancel()
		n, err := w.s.Flush(tanda)
		if n > 0 {
			slog.Info("avisos al teléfono enviados", "envíos", n)
		}
		if err != nil && ctx.Err() == nil && tanda.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
			err = nil // se acabó la tanda, no el trabajo
		}
		return err
	})
}

func registerPush(workers *river.Workers, s *push.Service, pool *pgxpool.Pool) *river.PeriodicJob {
	river.AddWorker(workers, &sendPushWorker{s: s, pool: pool})
	return river.NewPeriodicJob(
		river.PeriodicInterval(20*time.Second),
		func() (river.JobArgs, *river.InsertOpts) { return SendPushArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)
}
