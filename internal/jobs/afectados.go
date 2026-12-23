package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Avisar a quien mantiene lo que usa algo que una propuesta cambia (internal/web/aviso_afectados.go). Va con lo pesado de
// Código: es una búsqueda de usos en los demás proyectos.
const (
	affectedTries   = 5
	affectedTimeout = 5 * time.Minute
)

// AffectedNoticeArgs pide mirar quién se ve afectado por una propuesta recién abierta.
type AffectedNoticeArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	Number    int       `json:"number"`
}

// Kind identifica el trabajo en la cola.
func (AffectedNoticeArgs) Kind() string { return "notify_affected" }

// InsertOpts: un solo repaso vivo por propuesta.
func (AffectedNoticeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueCode, MaxAttempts: affectedTries,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// AffectedNoticer mira y avisa (lo cumple la capa web).
type AffectedNoticer interface {
	RunAffectedNotice(ctx context.Context, args AffectedNoticeArgs) error
}

type affectedNoticeWorker struct {
	river.WorkerDefaults[AffectedNoticeArgs]
	n AffectedNoticer
}

// Timeout: varias tandas de búsqueda, cada una con su tope.
func (*affectedNoticeWorker) Timeout(*river.Job[AffectedNoticeArgs]) time.Duration {
	return affectedTimeout
}

func (w *affectedNoticeWorker) Work(ctx context.Context, job *river.Job[AffectedNoticeArgs]) error {
	return w.n.RunAffectedNotice(ctx, job.Args)
}

// WithAffectedNotices activa el aviso a los afectados.
func WithAffectedNotices(n AffectedNoticer) Option { return func(o *options) { o.affected = n } }

// EnqueueAffectedNotice encola el repaso de una propuesta.
func EnqueueAffectedNotice(ctx context.Context, rc *river.Client[pgx.Tx], args AffectedNoticeArgs) error {
	_, err := rc.Insert(ctx, args, nil)
	return err
}
