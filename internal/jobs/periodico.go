package jobs

import (
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Trabajos que se vuelven a pedir solos (los del reloj y el refresco). Uno que falla siempre no se acumula: mientras hay uno
// vivo, también esperando su reintento, no entra otro; tiene pocos intentos con espera creciente y corta, y al agotarlos queda
// descartado, que es lo que cuenta jighub_river_jobs_discarded_last_hour y avisa (ColaRiverConFallidos).
const (
	periodicAttempts = 3
	periodicWait     = 30 * time.Second // por intento: 30 s y 1 min
)

// periodicOpts son las opciones de esos trabajos. Uno en curso que se quede huérfano impediría el siguiente: por eso todos laten
// (latido.go).
func periodicOpts(queue string) river.InsertOpts {
	return river.InsertOpts{
		Queue: queue, MaxAttempts: periodicAttempts,
		UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

type periodicDefaults[T river.JobArgs] struct{ river.WorkerDefaults[T] }

// NextRetry implementa river.Worker.
func (periodicDefaults[T]) NextRetry(job *river.Job[T]) time.Time {
	return time.Now().Add(time.Duration(job.Attempt) * periodicWait)
}
