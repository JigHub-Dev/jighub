package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// «Llevar al unirse» (llevar/alunir.go). Comparte la cola de «unir cuando pase»: los dos hacen más tarde, a nombre de alguien,
// algo que casi todo el tiempo espera a jig. El trabajo se encola al unirse; el barrido recupera lo que se quede sin él.
const (
	backportTries      = 6
	backportTimeout    = 15 * time.Minute
	backportSweepEvery = 10 * time.Minute
)

// BackportArgs pide llevar a sus troncos lo pedido de la propuesta #Number. Repetirlo no lo aplica dos veces.
type BackportArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	Number    int       `json:"number"`
}

// Kind identifica el trabajo en la cola.
func (BackportArgs) Kind() string { return "backport_on_merge" }

// InsertOpts no los hace únicos: el que está corriendo pudo leer antes de la petición que encola este.
func (BackportArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueAutoMerge, MaxAttempts: backportTries}
}

// Backporter lleva lo pedido (lo cumple la capa web). El error de RunBackports es pasajero; last: es el último intento.
type Backporter interface {
	RunBackports(ctx context.Context, args BackportArgs, last bool) error
	StuckBackports(ctx context.Context) ([]BackportArgs, error)
}

type backportWorker struct {
	river.WorkerDefaults[BackportArgs]
	b Backporter
}

// Timeout: cada tronco es un `graft`, y jig corre el `check` del proyecto.
func (*backportWorker) Timeout(*river.Job[BackportArgs]) time.Duration { return backportTimeout }

func (w *backportWorker) Work(ctx context.Context, job *river.Job[BackportArgs]) error {
	return w.b.RunBackports(ctx, job.Args, job.Attempt >= job.MaxAttempts)
}

// BackportSweepArgs pide buscar lo que quedó esperando de propuestas ya unidas.
type BackportSweepArgs struct{}

// Kind identifica el trabajo en la cola.
func (BackportSweepArgs) Kind() string { return "backport_sweep" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (BackportSweepArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueAutoMerge) }

type backportSweepWorker struct {
	periodicDefaults[BackportSweepArgs]
	b Backporter
}

func (w *backportSweepWorker) Work(ctx context.Context, _ *river.Job[BackportSweepArgs]) error {
	stuck, err := w.b.StuckBackports(ctx)
	if err != nil || len(stuck) == 0 {
		return err
	}
	// Estos sí son únicos: con la cola parada no se amontonan de barrido en barrido.
	once := periodicOpts(QueueAutoMerge)
	once.UniqueOpts.ByArgs = true
	params := make([]river.InsertManyParams, len(stuck))
	for i, a := range stuck {
		params[i] = river.InsertManyParams{Args: a, InsertOpts: &once}
	}
	_, err = river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params)
	return err
}

func registerBackports(workers *river.Workers, b Backporter) *river.PeriodicJob {
	river.AddWorker(workers, &backportWorker{b: b})
	river.AddWorker(workers, &backportSweepWorker{b: b})
	return river.NewPeriodicJob(river.PeriodicInterval(backportSweepEvery),
		func() (river.JobArgs, *river.InsertOpts) { return BackportSweepArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// WithBackports activa llevar al unirse.
func WithBackports(b Backporter) Option { return func(o *options) { o.backporter = b } }

// EnqueueBackports encola llevar lo pedido de una propuesta.
func EnqueueBackports(ctx context.Context, rc *river.Client[pgx.Tx], args BackportArgs) error {
	_, err := rc.Insert(ctx, args, nil)
	return err
}
