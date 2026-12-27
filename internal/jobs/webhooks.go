package jobs

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/db"
	"jighub/internal/webhooks"
)

// DeliverWebhookArgs pide un intento de entrega de un webhook. Los reintentos usan el retroceso exponencial de webhooks.Backoff.
type DeliverWebhookArgs struct {
	DeliveryID uuid.UUID `json:"delivery_id"`
}

// Kind identifica el trabajo en la cola.
func (DeliverWebhookArgs) Kind() string { return "deliver_webhook" }

// InsertOpts fija la cola de las entregas y los intentos por entrega.
func (DeliverWebhookArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueWebhooks, MaxAttempts: webhooks.MaxAttempts}
}

type deliverWebhookWorker struct {
	river.WorkerDefaults[DeliverWebhookArgs]
	svc   *webhooks.Service
	turns *turns
	waits sync.Map // id del trabajo -> espera que no es la del escalón (webhooks.Result.After), para NextRetry
}

func (w *deliverWebhookWorker) Work(ctx context.Context, job *river.Job[DeliverWebhookArgs]) error {
	t, found, err := w.svc.TurnOf(ctx, job.Args.DeliveryID)
	if err != nil || !found { // con el webhook borrado no queda nada que entregar
		return err
	}
	if t.Sends {
		release, wait := w.turns.takeFor(t.Owner, t.Org, t.Hook, job.Queue != QueueWebhooks, t.Host, w.svc.HostPace())
		if release == nil {
			return river.JobSnooze(wait)
		}
		defer release()
	}
	res, err := w.svc.Deliver(ctx, job.Args.DeliveryID, job.Attempt, job.MaxAttempts)
	if err != nil {
		return err
	}
	if res.Retry {
		if res.After > 0 && job.Attempt < job.MaxAttempts {
			w.waits.Store(job.ID, res.After)
		}
		return &retryError{msg: res.Err}
	}
	return nil
}

// NextRetry da la espera exponencial entre intentos, o la que diga la entrega si el destino pidió esperar.
func (w *deliverWebhookWorker) NextRetry(job *river.Job[DeliverWebhookArgs]) time.Time {
	wait := webhooks.Backoff(job.Attempt)
	if asked, ok := w.waits.LoadAndDelete(job.ID); ok {
		wait = asked.(time.Duration)
	}
	return time.Now().Add(wait)
}

// Timeout deja un margen sobre el tope de la petición HTTP.
func (w *deliverWebhookWorker) Timeout(*river.Job[DeliverWebhookArgs]) time.Duration {
	return 30 * time.Second
}

type retryError struct{ msg string }

func (e *retryError) Error() string { return "la entrega falló: " + e.msg } // idioma: no, error de la cola: registro

// PurgeWebhooksArgs borra el historial de entregas viejo; corre cada hora.
type PurgeWebhooksArgs struct{}

// Kind identifica el trabajo en la cola.
func (PurgeWebhooksArgs) Kind() string { return "purge_webhook_deliveries" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (PurgeWebhooksArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type purgeWebhooksWorker struct {
	periodicDefaults[PurgeWebhooksArgs]
	svc *webhooks.Service
}

func (w *purgeWebhooksWorker) Work(ctx context.Context, _ *river.Job[PurgeWebhooksArgs]) error {
	n, err := w.svc.Purge(ctx)
	if n > 0 {
		slog.Info("historial de webhooks depurado", "entregas", n)
	}
	return err
}

// DailyReportArgs encola los partes diarios al chat a los que les llegó su hora (webhooks/diario.go).
type DailyReportArgs struct{}

// Kind identifica el trabajo en la cola.
func (DailyReportArgs) Kind() string { return "chat_daily_report" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (DailyReportArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type dailyReportWorker struct {
	periodicDefaults[DailyReportArgs]
	svc *webhooks.Service
}

// Timeout da tiempo a contar lo de muchos proyectos; lo que no quepa sale en la pasada siguiente.
func (w *dailyReportWorker) Timeout(*river.Job[DailyReportArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *dailyReportWorker) Work(ctx context.Context, _ *river.Job[DailyReportArgs]) error {
	n, err := w.svc.SendDaily(ctx, time.Now())
	if n > 0 {
		slog.Info("partes diarios encolados", "partes", n)
	}
	return err
}

func registerWebhooks(workers *river.Workers, svc *webhooks.Service) []*river.PeriodicJob {
	river.AddWorker(workers, &deliverWebhookWorker{svc: svc, turns: newTurns()})
	river.AddWorker(workers, &purgeWebhooksWorker{svc: svc})
	river.AddWorker(workers, &registerWebhookWorker{svc: svc})
	river.AddWorker(workers, &dailyReportWorker{svc: svc})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return PurgeWebhooksArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false},
	), river.NewPeriodicJob(
		river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return DailyReportArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false},
	)}
}

// WebhookQueue encola las entregas en River (webhooks.Enqueuer).
type WebhookQueue struct {
	Client *river.Client[pgx.Tx]
	// Pool permite guardar la entrega y su trabajo en una transacción; sin él van por separado.
	Pool *pgxpool.Pool
}

// Atomically implementa webhooks.Atomic.
func (q WebhookQueue) Atomically(ctx context.Context, fn func(context.Context) error) error {
	if q.Pool == nil {
		return fn(ctx)
	}
	tx, err := db.Begin(ctx, q.Pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := fn(in); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Enqueue implementa webhooks.Enqueuer. Dentro de una transacción (db.WithTx), el trabajo entra con la entrega.
func (q WebhookQueue) Enqueue(ctx context.Context, id uuid.UUID, priority int) error {
	args, opts := DeliverWebhookArgs{DeliveryID: id}, &river.InsertOpts{Priority: priority}
	if tx, ok := db.TxFrom(ctx); ok {
		_, err := q.Client.InsertTx(ctx, tx, args, opts)
		return err
	}
	_, err := q.Client.Insert(ctx, args, opts)
	return err
}

// Defer implementa webhooks.Deferrer.
func (q WebhookQueue) Defer(ctx context.Context, p webhooks.Pending) error {
	_, err := q.Client.Insert(ctx, RegisterWebhookArgs{Pending: p}, nil)
	return err
}

// RegisterWebhookArgs reintenta registrar las entregas de un evento que falló al emitirse.
type RegisterWebhookArgs struct {
	webhooks.Pending
}

// Kind identifica el trabajo en la cola.
func (RegisterWebhookArgs) Kind() string { return "register_webhook_deliveries" }

// InsertOpts fija la cola y los intentos: agotados, el trabajo queda descartado y se ve en las métricas.
func (RegisterWebhookArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueNotices, MaxAttempts: noticeAttempts}
}

type registerWebhookWorker struct {
	river.WorkerDefaults[RegisterWebhookArgs]
	svc *webhooks.Service
}

func (w *registerWebhookWorker) Work(ctx context.Context, job *river.Job[RegisterWebhookArgs]) error {
	return w.svc.RegisterPending(ctx, job.Args.Pending)
}
