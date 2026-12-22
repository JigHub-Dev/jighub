package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"jighub/internal/notify"
)

// Reparto de avisos (notify/reparto.go): el trabajo se inserta en la transacción que guarda el evento.

const (
	// Con la espera por omisión de River (intento⁴ segundos), doce intentos son unas siete horas y veinticinco, semanas.
	noticeAttempts   = 12
	securityAttempts = 25
)

// FanoutArgs reparte un evento guardado.
type FanoutArgs struct {
	notify.Fanout
}

// Kind identifica el trabajo en la cola.
func (FanoutArgs) Kind() string { return "fan_out_event" }

// InsertOpts manda la seguridad a la cola del correo, donde nada de lo general la retrasa; el resto va en la de avisos, que
// la versión anterior no atiende. Los intentos son finitos.
func (a FanoutArgs) InsertOpts() river.InsertOpts {
	if a.Security {
		return river.InsertOpts{Queue: QueueMail, MaxAttempts: securityAttempts}
	}
	return river.InsertOpts{Queue: QueueNotices, MaxAttempts: noticeAttempts}
}

type fanoutWorker struct {
	river.WorkerDefaults[FanoutArgs]
	hub *notify.Hub
}

func (w *fanoutWorker) Work(ctx context.Context, job *river.Job[FanoutArgs]) error {
	return w.hub.RunFanout(ctx, job.Args.Fanout)
}

// Timeout: avisar a toda una organización grande va persona a persona.
func (w *fanoutWorker) Timeout(*river.Job[FanoutArgs]) time.Duration { return 5 * time.Minute }

// fanoutQueue implementa notify.Queue.
type fanoutQueue struct{ client *river.Client[pgx.Tx] }

func (q fanoutQueue) EnqueueFanout(ctx context.Context, tx pgx.Tx, f notify.Fanout) error {
	_, err := q.client.InsertTx(ctx, tx, FanoutArgs{Fanout: f}, nil)
	return err
}
