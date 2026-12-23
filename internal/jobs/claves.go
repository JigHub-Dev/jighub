package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/claves"
	"jighub/internal/store"
)

// Trabajo de las claves filtradas: revisa por tandas lo que entró en el tronco y su historia (internal/claves).

// ScanSecretsArgs pide revisar un proyecto. No lleva contenido: solo cuál.
type ScanSecretsArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	// All: toda la historia y todos los troncos, aunque la búsqueda esté apagada (antes de que más gente vea el proyecto).
	All bool `json:"all,omitempty"`
}

// Kind identifica el trabajo en la cola.
func (ScanSecretsArgs) Kind() string { return "scan_secrets" }

// InsertOpts: uno por proyecto a la vez. Va en la cola de código, que no tiene puestos de sobra para una propia; una versión
// anterior que lo descarte no pierde nada, porque el repaso del tronco lo vuelve a pedir.
func (ScanSecretsArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueCode, MaxAttempts: 5, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// scanSecretsPause separa dos tandas del mismo proyecto, para que la historia larga de uno no ocupe la cola.
const scanSecretsPause = 5 * time.Second

type scanSecretsWorker struct {
	river.WorkerDefaults[ScanSecretsArgs]
	q   store.Querier
	svc *claves.Service
}

// Timeout cubre una tanda (claves) con un jig lento.
func (*scanSecretsWorker) Timeout(*river.Job[ScanSecretsArgs]) time.Duration { return 3 * time.Minute }

func (w *scanSecretsWorker) Work(ctx context.Context, job *river.Job[ScanSecretsArgs]) error {
	p, err := w.q.GetProjectByID(ctx, job.Args.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	step := w.svc.Step
	if job.Args.All {
		step = w.svc.StepAll
	}
	more, err := step(ctx, p)
	if err != nil {
		return err
	}
	if more {
		return river.JobSnooze(scanSecretsPause)
	}
	return nil
}

// WithSecrets activa la revisión de claves filtradas.
func WithSecrets(s *claves.Service) Option { return func(o *options) { o.secrets = s } }

// ReviewSecrets pide revisar en segundo plano toda la historia y los troncos de un proyecto (claves.Service.Later).
func ReviewSecrets(rc *river.Client[pgx.Tx]) func(context.Context, uuid.UUID) error {
	return func(ctx context.Context, project uuid.UUID) error {
		_, err := rc.Insert(ctx, ScanSecretsArgs{ProjectID: project, All: true}, nil)
		return err
	}
}

// enqueueSecrets pide revisar lo nuevo de un proyecto. Sin el trabajo dado de alta no hace nada.
func enqueueSecrets(ctx context.Context, project uuid.UUID) {
	rc := river.ClientFromContext[pgx.Tx](ctx)
	if _, err := rc.Insert(ctx, ScanSecretsArgs{ProjectID: project}, nil); err != nil {
		slog.Warn("no se pudo encolar la revisión de claves", "proyecto", project, "error", err)
	}
}
