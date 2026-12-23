package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// Las cadenas de propuestas al día solas (proposals/puesta_al_dia.go). Cola propia: la versión anterior no la atiende. El trabajo
// se encola en la transacción que guarda que la de abajo entró o cambió; el barrido recupera lo que se quede sin trabajo.
const (
	QueueRestack   = "cadenas"
	restackWorkers = 1 // no caben más en el pool (TestLasColasCabenEnElPool)
	// Lo pasajero se reintenta con la espera creciente de River; en el último intento se deja dicho que no se pudo.
	restackTries      = 6
	restackTimeout    = 15 * time.Minute
	restackSweepEvery = 5 * time.Minute
)

// RestackArgs pide poner al día lo que va encima de la #Number. Repetirlo no hace nada de más.
type RestackArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	Number    int       `json:"number"`
}

// Kind identifica el trabajo en la cola.
func (RestackArgs) Kind() string { return "restack_chain" }

// InsertOpts no los hace únicos: el que está corriendo pudo mirar antes del cambio que pide este.
func (RestackArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueRestack, MaxAttempts: restackTries}
}

// Restacker pone al día las cadenas (lo cumple la capa web). El error de RunRestack es pasajero; last: es el último intento.
type Restacker interface {
	RunRestack(ctx context.Context, args RestackArgs, last bool) error
	ChainsBehind(ctx context.Context) ([]RestackArgs, error)
}

type restackWorker struct {
	river.WorkerDefaults[RestackArgs]
	r Restacker
}

// Timeout: rehacer una cadena lee de jig archivo por archivo.
func (*restackWorker) Timeout(*river.Job[RestackArgs]) time.Duration { return restackTimeout }

func (w *restackWorker) Work(ctx context.Context, job *river.Job[RestackArgs]) error {
	return w.r.RunRestack(ctx, job.Args, job.Attempt >= job.MaxAttempts)
}

// RestackSweepArgs pide buscar las cadenas que se quedaron atrás sin trabajo que las mueva.
type RestackSweepArgs struct{}

// Kind identifica el trabajo en la cola.
func (RestackSweepArgs) Kind() string { return "restack_chain_sweep" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RestackSweepArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueRestack) }

type restackSweepWorker struct {
	periodicDefaults[RestackSweepArgs]
	r Restacker
}

func (w *restackSweepWorker) Work(ctx context.Context, _ *river.Job[RestackSweepArgs]) error {
	behind, err := w.r.ChainsBehind(ctx)
	if err != nil || len(behind) == 0 {
		return err
	}
	// Estos sí son únicos: con la cola parada no se amontonan de barrido en barrido.
	once := periodicOpts(QueueRestack)
	once.UniqueOpts.ByArgs = true
	params := make([]river.InsertManyParams, len(behind))
	for i, a := range behind {
		params[i] = river.InsertManyParams{Args: a, InsertOpts: &once}
	}
	_, err = river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params)
	return err
}

func registerRestacks(workers *river.Workers, r Restacker) *river.PeriodicJob {
	river.AddWorker(workers, &restackWorker{r: r})
	river.AddWorker(workers, &restackSweepWorker{r: r})
	return river.NewPeriodicJob(river.PeriodicInterval(restackSweepEvery),
		func() (river.JobArgs, *river.InsertOpts) { return RestackSweepArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// RestackQueueLimit es la cola para la sonda de atasco: solo existe con WithRestacks, por eso no va en QueueLimits.
func RestackQueueLimit() QueueLimit {
	return QueueLimit{Name: QueueRestack, MaxWorkers: restackWorkers, RunningWindow: restackTimeout + 15*time.Minute}
}

// WithRestacks activa la cola que pone al día las cadenas.
func WithRestacks(r Restacker) Option { return func(o *options) { o.restacker = r } }

// EnqueueRestack encola la puesta al día dentro de tx.
func EnqueueRestack(ctx context.Context, rc *river.Client[pgx.Tx], tx pgx.Tx, args RestackArgs) error {
	_, err := rc.InsertTx(ctx, tx, args, nil)
	return err
}
