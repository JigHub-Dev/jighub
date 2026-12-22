package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// El reloj de las tareas en runners: seguir las ejecuciones, lanzar lo automático (on y at) y borrar lo vencido. Va en su cola:
// la versión anterior no la atiende y no descarta lo que no conoce. No entra en la cuenta del pool: como las entregas de
// webhooks, pasa casi todo el tiempo esperando a jig sin conexión tomada.

// QueueTasks es la cola de las tareas en runners.
const QueueTasks = "tareas"

const (
	taskTickEvery  = time.Minute
	taskCleanEvery = time.Hour
)

// TaskClock es lo que la cola hace con las tareas (*tasks.Runs).
type TaskClock interface {
	Tick(ctx context.Context) error
	Clean(ctx context.Context) error
}

// TickTasksArgs sigue las ejecuciones vivas y lanza lo que toque.
type TickTasksArgs struct{}

// Kind identifica el trabajo en la cola.
func (TickTasksArgs) Kind() string { return "tick_tasks" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (TickTasksArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueTasks) }

// CleanTasksArgs borra ejecuciones y archivos vencidos.
type CleanTasksArgs struct{}

// Kind identifica el trabajo en la cola.
func (CleanTasksArgs) Kind() string { return "clean_task_runs" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (CleanTasksArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueTasks) }

type tickTasksWorker struct {
	periodicDefaults[TickTasksArgs]
	c TaskClock
}

func (w *tickTasksWorker) Work(ctx context.Context, _ *river.Job[TickTasksArgs]) error {
	return w.c.Tick(ctx)
}

// Timeout da más que el minuto por omisión de River: hay una llamada a jig por ejecución y por proyecto con máquinas.
func (w *tickTasksWorker) Timeout(*river.Job[TickTasksArgs]) time.Duration { return 10 * time.Minute }

type cleanTasksWorker struct {
	periodicDefaults[CleanTasksArgs]
	c TaskClock
}

func (w *cleanTasksWorker) Work(ctx context.Context, _ *river.Job[CleanTasksArgs]) error {
	return w.c.Clean(ctx)
}

// Timeout: borrar en disco puede tardar.
func (w *cleanTasksWorker) Timeout(*river.Job[CleanTasksArgs]) time.Duration { return 10 * time.Minute }

// TaskQueueLimit es la cola de las tareas para la sonda de atasco: solo existe con WithTasks, por eso no va en QueueLimits.
func TaskQueueLimit() QueueLimit {
	return QueueLimit{Name: QueueTasks, MaxWorkers: 1, RunningWindow: 15 * time.Minute}
}

// WithTasks activa el reloj de las tareas en runners.
func WithTasks(c TaskClock) Option { return func(o *options) { o.tasks = c } }

func registerTasks(workers *river.Workers, c TaskClock) []*river.PeriodicJob {
	river.AddWorker(workers, &tickTasksWorker{c: c})
	river.AddWorker(workers, &cleanTasksWorker{c: c})
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(taskTickEvery),
			func() (river.JobArgs, *river.InsertOpts) { return TickTasksArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true}),
		river.NewPeriodicJob(river.PeriodicInterval(taskCleanEvery),
			func() (river.JobArgs, *river.InsertOpts) { return CleanTasksArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: false}),
	}
}
