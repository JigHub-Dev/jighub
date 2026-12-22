package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/candado"
	"jighub/internal/espacio"
)

// El reparto del tope de espacio y sus avisos (internal/espacio): cada minuto se mide lo que ocupa cada dueño, se reajustan los
// topes de sus proyectos en jig y se avisa a quien se acerca.

// diskFullWait es cuánto espera un trabajo que solo calcula cosas derivadas cuando el disco está casi lleno.
const diskFullWait = 10 * time.Minute

// SweepSpaceArgs es el trabajo periódico.
type SweepSpaceArgs struct{}

// Kind implementa river.JobArgs.
func (SweepSpaceArgs) Kind() string { return "sweep_space" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepSpaceArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type sweepSpaceWorker struct {
	periodicDefaults[SweepSpaceArgs]
	svc  *espacio.Service
	pool *pgxpool.Pool
}

// Work implementa river.Worker. Con cerrojo: dos vueltas a la vez leerían el mismo nivel avisado y avisarían dos veces. Una
// vuelta incompleta es un fallo del trabajo, para que se reintente y, si sigue, avise.
func (w *sweepSpaceWorker) Work(ctx context.Context, _ *river.Job[SweepSpaceArgs]) error {
	return candado.ASolas(ctx, w.pool, "jighub:espacio", w.svc.Sweep)
}

// Timeout implementa river.Worker.
func (w *sweepSpaceWorker) Timeout(*river.Job[SweepSpaceArgs]) time.Duration { return 10 * time.Minute }

// WithSpace activa el reparto periódico del espacio.
func WithSpace(s *espacio.Service) Option { return func(o *options) { o.space = s } }

func registerSpace(workers *river.Workers, svc *espacio.Service, pool *pgxpool.Pool) []*river.PeriodicJob {
	river.AddWorker(workers, &sweepSpaceWorker{svc: svc, pool: pool})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return SweepSpaceArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)}
}
