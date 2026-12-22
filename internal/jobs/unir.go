package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// «Unir cuando pase» (proposals/automerge.go). Cola propia: la versión anterior no la atiende y no descarta lo que no conoce. No
// entra en la cuenta del pool: como las tareas en runners, pasa casi todo el tiempo esperando a jig sin conexión tomada.
const (
	QueueAutoMerge   = "unir"
	autoMergeWorkers = 2
	// Lo pasajero (jig sin responder, la propuesta ocupada, sin memoria) se reintenta con la espera creciente de River, algo más
	// de un cuarto de hora en total; en el último intento la petición se quita y se avisa.
	autoMergeTries   = 6
	autoMergeTimeout = 20 * time.Minute
)

// AutoMergeArgs pide evaluar la unión pedida de una propuesta. Evaluar es idempotente.
type AutoMergeArgs struct {
	ProjectID  uuid.UUID `json:"project_id"`
	ProposalID uuid.UUID `json:"proposal_id"`
}

// Kind identifica el trabajo en la cola.
func (AutoMergeArgs) Kind() string { return "merge_when_passes" }

// InsertOpts: una evaluación viva por propuesta.
func (AutoMergeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueAutoMerge, MaxAttempts: autoMergeTries,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// AutoMerger evalúa una petición (lo cumple la capa web). El error es pasajero; last: es el último intento.
type AutoMerger interface {
	RunAutoMerge(ctx context.Context, args AutoMergeArgs, last bool) error
}

type autoMergeWorker struct {
	river.WorkerDefaults[AutoMergeArgs]
	m AutoMerger
}

// Timeout: unir espera a jig, que corre el `check` del proyecto.
func (*autoMergeWorker) Timeout(*river.Job[AutoMergeArgs]) time.Duration { return autoMergeTimeout }

func (w *autoMergeWorker) Work(ctx context.Context, job *river.Job[AutoMergeArgs]) error {
	return w.m.RunAutoMerge(ctx, job.Args, job.Attempt >= job.MaxAttempts)
}

// AutoMergeQueueLimit es la cola para la sonda de atasco: solo existe con WithAutoMerge, por eso no va en QueueLimits.
func AutoMergeQueueLimit() QueueLimit {
	return QueueLimit{Name: QueueAutoMerge, MaxWorkers: autoMergeWorkers, RunningWindow: autoMergeTimeout + 15*time.Minute}
}

// WithAutoMerge activa la cola de las uniones pedidas.
func WithAutoMerge(m AutoMerger) Option { return func(o *options) { o.autoMerge = m } }

// EnqueueAutoMerge encola la evaluación de una petición.
func EnqueueAutoMerge(ctx context.Context, rc *river.Client[pgx.Tx], args AutoMergeArgs) error {
	_, err := rc.Insert(ctx, args, nil)
	return err
}
