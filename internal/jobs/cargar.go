package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Las importaciones del archivo de issues (internal/issueload) van en la cola de las exportaciones y comparten sus turnos.

// LoadIssuesArgs comprueba o mete un archivo subido (issue_file_imports). Phase distingue los dos pasos, para que el segundo
// no se descarte por repetido mientras el primero termina.
type LoadIssuesArgs struct {
	ImportID uuid.UUID `json:"import_id" river:"unique"`
	Phase    string    `json:"phase" river:"unique"`
}

// Kind identifica el trabajo en la cola.
func (LoadIssuesArgs) Kind() string { return "load_issue_file" }

// InsertOpts: cola de las exportaciones, 3 intentos y uno solo vivo por archivo y fase.
func (LoadIssuesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueCommon, MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// SweepLoadsArgs caduca lo subido que nadie confirmó y borra sus archivos.
type SweepLoadsArgs struct{}

// Kind identifica el trabajo en la cola.
func (SweepLoadsArgs) Kind() string { return "sweep_issue_loads" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepLoadsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

// IssueLoader comprueba, mete y barre los archivos (lo cumple issueload.Service).
type IssueLoader interface {
	Run(ctx context.Context, id uuid.UUID) error
	Fail(ctx context.Context, id uuid.UUID, why string)
	Sweep(ctx context.Context) error
}

type loadIssuesWorker struct {
	river.WorkerDefaults[LoadIssuesArgs]
	l     IssueLoader
	largo *turnoLargo
}

// Timeout da margen a un archivo grande.
func (*loadIssuesWorker) Timeout(*river.Job[LoadIssuesArgs]) time.Duration { return exportTimeout }

func (w *loadIssuesWorker) Work(ctx context.Context, job *river.Job[LoadIssuesArgs]) error {
	release, ok := w.largo.take()
	if !ok {
		return river.JobSnooze(turnoEspera)
	}
	defer release()
	err := w.l.Run(ctx, job.Args.ImportID)
	if err != nil && job.Attempt >= job.MaxAttempts {
		// El plazo pudo vencer: anotar el fallo no depende de él.
		w.l.Fail(context.WithoutCancel(ctx), job.Args.ImportID, textos.ProyectoBaseBCargaFallo.T(textos.ProyectoBaseBEnEspanol))
	}
	return err
}

type sweepLoadsWorker struct {
	periodicDefaults[SweepLoadsArgs]
	l IssueLoader
}

func (w *sweepLoadsWorker) Work(ctx context.Context, _ *river.Job[SweepLoadsArgs]) error {
	return w.l.Sweep(ctx)
}

func registerLoads(workers *river.Workers, l IssueLoader, largo *turnoLargo) *river.PeriodicJob {
	river.AddWorker(workers, &loadIssuesWorker{l: l, largo: largo})
	river.AddWorker(workers, &sweepLoadsWorker{l: l})
	return river.NewPeriodicJob(river.PeriodicInterval(exportSweep),
		func() (river.JobArgs, *river.InsertOpts) { return SweepLoadsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// WithIssueLoads activa la importación de archivos de issues. Va con WithIssueExports: comparten cola.
func WithIssueLoads(l IssueLoader) Option { return func(o *options) { o.loads = l } }

// EnqueueIssueLoad encola una fase del archivo id.
func EnqueueIssueLoad(ctx context.Context, rc *river.Client[pgx.Tx], id uuid.UUID, phase string) error {
	_, err := rc.Insert(ctx, LoadIssuesArgs{ImportID: id, Phase: phase}, nil)
	return err
}

// Dicho dice en el idioma de ctx un motivo que un trabajo dejó guardado; otra cosa sale igual.
func Dicho(ctx context.Context, stored string) string {
	for _, t := range []idioma.Texto{textos.ProyectoBaseBCargaFallo, textos.ProyectoBaseBCopiaSinMotivo, textos.ProyectoBaseBCopiaOcupado,
		textos.ProyectoBaseBTrabajoFallo, textos.ProyectoBaseBSinEntrega} {
		if stored == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return stored
}
