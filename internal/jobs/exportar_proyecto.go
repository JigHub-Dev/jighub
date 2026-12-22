package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Exportar un proyecto entero (internal/projectexport) va en la cola de las exportaciones, con sus puestos y su turno por
// organización, y aparta memoria del fondo como las demás tareas que leen muchos archivos.

// projectExportMemory cubre lo que no va a disco: la ventana de archivos leídos por adelantado, los diffs de una propuesta,
// una página de comentarios y el índice del zip.
const projectExportMemory = 40 << 20

// ExportProjectArgs prepara el archivo de un pedido (project_exports).
type ExportProjectArgs struct {
	ExportID uuid.UUID `json:"export_id" river:"unique"`
}

// Kind identifica el trabajo en la cola.
func (ExportProjectArgs) Kind() string { return "export_project" }

// InsertOpts: cola de exportar, 3 intentos y uno solo vivo por pedido.
func (ExportProjectArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueExport, MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// SweepProjectExportsArgs caduca las exportaciones de proyecto vencidas y borra sus archivos.
type SweepProjectExportsArgs struct{}

// Kind identifica el trabajo en la cola.
func (SweepProjectExportsArgs) Kind() string { return "sweep_project_exports" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepProjectExportsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueExport) }

// ProjectExporter prepara y barre las exportaciones de proyecto (lo cumple projectexport.Service).
type ProjectExporter interface {
	Run(ctx context.Context, id uuid.UUID) error
	Fail(ctx context.Context, id uuid.UUID, why string)
	Sweep(ctx context.Context) error
}

type exportProjectWorker struct {
	river.WorkerDefaults[ExportProjectArgs]
	e     ProjectExporter
	turns *orgTurns
}

// Timeout da margen a un proyecto grande.
func (*exportProjectWorker) Timeout(*river.Job[ExportProjectArgs]) time.Duration {
	return exportTimeout
}

func (w *exportProjectWorker) Work(ctx context.Context, job *river.Job[ExportProjectArgs]) error {
	release, ok := w.turns.take(ctx)
	if !ok {
		return river.JobSnooze(orgWait)
	}
	defer release()
	held, free, err := reserveIndexing(ctx, projectExportMemory)
	if err != nil {
		return err
	}
	defer free()
	err = w.e.Run(held, job.Args.ExportID)
	if err != nil && job.Attempt >= job.MaxAttempts {
		// El plazo pudo vencer: anotar el fallo no depende de él.
		w.e.Fail(context.WithoutCancel(ctx), job.Args.ExportID, "No se pudo preparar el archivo. Pide otra; si se repite, avisa a quien administra la instalación.")
	}
	return err
}

type sweepProjectExportsWorker struct {
	periodicDefaults[SweepProjectExportsArgs]
	e ProjectExporter
}

func (w *sweepProjectExportsWorker) Work(ctx context.Context, _ *river.Job[SweepProjectExportsArgs]) error {
	return w.e.Sweep(ctx)
}

func registerProjectExports(workers *river.Workers, e ProjectExporter, turns *orgTurns) *river.PeriodicJob {
	river.AddWorker(workers, &exportProjectWorker{e: e, turns: turns})
	river.AddWorker(workers, &sweepProjectExportsWorker{e: e})
	return river.NewPeriodicJob(river.PeriodicInterval(exportSweep),
		func() (river.JobArgs, *river.InsertOpts) { return SweepProjectExportsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// WithProjectExports activa las exportaciones de proyecto.
func WithProjectExports(e ProjectExporter) Option { return func(o *options) { o.projectExports = e } }

// EnqueueProjectExport encola la preparación del pedido id.
func EnqueueProjectExport(ctx context.Context, rc *river.Client[pgx.Tx], id uuid.UUID) error {
	_, err := rc.Insert(ctx, ExportProjectArgs{ExportID: id}, nil)
	return err
}
