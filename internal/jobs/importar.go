package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// QueueImport es la cola de las importaciones desde git: pocas a la vez, para que clonar repositorios grandes no ahogue el resto.
const QueueImport = "importar"

// ImportProjectArgs pide hacer (o seguir) una importación de proyecto desde git. Todo lo demás está en la fila `project_imports`.
type ImportProjectArgs struct {
	ImportID uuid.UUID `json:"import_id"`
}

// Kind identifica el trabajo en la cola.
func (ImportProjectArgs) Kind() string { return "import_project" }

// InsertOpts: cola propia, 4 intentos (el último cierra la importación como fallida) y sin duplicar mientras haya uno vivo; un trabajo
// terminado o descartado no cuenta, así que «Reanudar» siempre puede volver a encolar.
func (ImportProjectArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueImport, MaxAttempts: 4,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// SweepImportsArgs borra tokens vencidos y carpetas de trabajo viejas. Lo dispara el reloj de River cada 10 minutos.
type SweepImportsArgs struct{}

// Kind identifica el trabajo en la cola.
func (SweepImportsArgs) Kind() string { return "sweep_imports" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepImportsArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type importWorker struct {
	river.WorkerDefaults[ImportProjectArgs]
	svc *onboarding.Service
}

// Timeout: clonar y escribir un repositorio grande tarda mucho más que el minuto que River concede por omisión.
func (*importWorker) Timeout(*river.Job[ImportProjectArgs]) time.Duration { return 3 * time.Hour }

func (w *importWorker) Work(ctx context.Context, job *river.Job[ImportProjectArgs]) error {
	run, stop := w.cancelWhileCloning(ctx, job.Args.ImportID)
	defer stop()
	err := w.svc.Run(run, job.Args.ImportID, job.Attempt >= job.MaxAttempts)
	if errors.Is(err, authz.ErrDiskFull) {
		return river.JobSnooze(time.Minute)
	}
	if errors.Is(err, onboarding.ErrPersonBusy) {
		return river.JobSnooze(15 * time.Second)
	}
	return err
}

// cancelEvery es cada cuánto se mira, mientras se clona, si la persona canceló.
const cancelEvery = 5 * time.Second

// cancelWhileCloning da un contexto que se corta si se cancela la importación mientras baja el repositorio: el intento
// siguiente ve la marca y la cierra. Cuando jig ya escribe no se corta.
func (w *importWorker) cancelWhileCloning(ctx context.Context, id uuid.UUID) (context.Context, func()) {
	run, cancel := context.WithCancel(ctx)
	go func() {
		t := time.NewTicker(cancelEvery)
		defer t.Stop()
		for {
			select {
			case <-run.Done():
				return
			case <-t.C:
				if imp, err := w.svc.Q.GetImport(run, id); err == nil && imp.CancelRequested && imp.State == onboarding.StCloning {
					cancel()
				}
			}
		}
	}()
	return run, cancel
}

type sweepImportsWorker struct {
	periodicDefaults[SweepImportsArgs]
	svc *onboarding.Service
}

// Timeout: borrar de jig lo que dejó una importación incluye su respaldo, que pasa del minuto que River concede por omisión.
func (*sweepImportsWorker) Timeout(*river.Job[SweepImportsArgs]) time.Duration {
	return 30 * time.Minute
}

func (w *sweepImportsWorker) Work(ctx context.Context, _ *river.Job[SweepImportsArgs]) error {
	w.svc.Sweep(ctx)
	return nil
}

// WithImports activa las importaciones de proyectos desde git.
func WithImports(s *onboarding.Service) Option { return func(o *options) { o.imports = s } }

func registerImports(workers *river.Workers, s *onboarding.Service) []*river.PeriodicJob {
	river.AddWorker(workers, &importWorker{svc: s})
	river.AddWorker(workers, &sweepImportsWorker{svc: s})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return SweepImportsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)}
}

// EnqueueImport pone una importación en la cola dentro de la transacción de quien la creó.
func EnqueueImport(rc *river.Client[pgx.Tx]) func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		_, err := rc.InsertTx(ctx, tx, ImportProjectArgs{ImportID: id}, nil)
		return err
	}
}
