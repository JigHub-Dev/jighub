package jobs

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/rls"
)

// QueueExport es la cola de las exportaciones e importaciones de issues (internal/issueexport e internal/issueload): leen o
// escriben un proyecto entero. Dos a la vez y como mucho una por organización (orgTurns).
const (
	QueueExport   = "exportar"
	exportWorkers = 2
	exportTimeout = 30 * time.Minute
	exportSweep   = 5 * time.Minute
)

// ExportIssuesArgs prepara el archivo de un pedido (issue_exports).
type ExportIssuesArgs struct {
	ExportID uuid.UUID `json:"export_id" river:"unique"`
}

// Kind identifica el trabajo en la cola.
func (ExportIssuesArgs) Kind() string { return "export_issues" }

// InsertOpts: cola propia, 3 intentos y uno solo vivo por pedido.
func (ExportIssuesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueExport, MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// SweepExportsArgs caduca las exportaciones vencidas y borra sus archivos.
type SweepExportsArgs struct{}

// Kind identifica el trabajo en la cola.
func (SweepExportsArgs) Kind() string { return "sweep_issue_exports" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepExportsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueExport) }

// IssueExporter prepara y barre las exportaciones (lo cumple issueexport.Service).
type IssueExporter interface {
	Run(ctx context.Context, id uuid.UUID) error
	Fail(ctx context.Context, id uuid.UUID, why string)
	Sweep(ctx context.Context) error
}

// orgTurns deja correr a la vez un solo trabajo de esta cola por organización: la que pide muchos no se queda los dos puestos.
// Por proceso, como los demás topes de la cola.
type orgTurns struct{ busy sync.Map }

// orgWait es cuánto se aplaza el que no tiene turno.
const orgWait = 30 * time.Second

func (t *orgTurns) take(ctx context.Context) (release func(), ok bool) {
	org := rls.From(ctx).Org // la del dato del trabajo (alcance.go)
	if _, taken := t.busy.LoadOrStore(org, true); taken {
		return nil, false
	}
	return func() { t.busy.Delete(org) }, true
}

type exportIssuesWorker struct {
	river.WorkerDefaults[ExportIssuesArgs]
	e     IssueExporter
	turns *orgTurns
}

// Timeout da margen a un proyecto grande.
func (*exportIssuesWorker) Timeout(*river.Job[ExportIssuesArgs]) time.Duration { return exportTimeout }

func (w *exportIssuesWorker) Work(ctx context.Context, job *river.Job[ExportIssuesArgs]) error {
	release, ok := w.turns.take(ctx)
	if !ok {
		return river.JobSnooze(orgWait)
	}
	defer release()
	err := w.e.Run(ctx, job.Args.ExportID)
	if err != nil && job.Attempt >= job.MaxAttempts {
		// El plazo pudo vencer: anotar el fallo no depende de él.
		w.e.Fail(context.WithoutCancel(ctx), job.Args.ExportID, "No se pudo preparar el archivo. Pide otra; si se repite, avisa a quien administra la instalación.")
	}
	return err
}

type sweepExportsWorker struct {
	periodicDefaults[SweepExportsArgs]
	e IssueExporter
}

func (w *sweepExportsWorker) Work(ctx context.Context, _ *river.Job[SweepExportsArgs]) error {
	return w.e.Sweep(ctx)
}

func registerExports(workers *river.Workers, e IssueExporter, turns *orgTurns) *river.PeriodicJob {
	river.AddWorker(workers, &exportIssuesWorker{e: e, turns: turns})
	river.AddWorker(workers, &sweepExportsWorker{e: e})
	return river.NewPeriodicJob(river.PeriodicInterval(exportSweep),
		func() (river.JobArgs, *river.InsertOpts) { return SweepExportsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// ExportQueueLimit es la cola de exportaciones para la sonda de atasco: como CopyQueueLimit, solo existe con su opción.
func ExportQueueLimit() QueueLimit {
	return QueueLimit{Name: QueueExport, MaxWorkers: exportWorkers, RunningWindow: exportTimeout + 15*time.Minute}
}

// WithIssueExports activa la cola de exportaciones de issues.
func WithIssueExports(e IssueExporter) Option { return func(o *options) { o.exports = e } }

// EnqueueIssueExport encola la preparación del pedido id.
func EnqueueIssueExport(ctx context.Context, rc *river.Client[pgx.Tx], id uuid.UUID) error {
	_, err := rc.Insert(ctx, ExportIssuesArgs{ExportID: id}, nil)
	return err
}
