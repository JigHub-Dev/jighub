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

// PlazoPeriodico es cuánto puede seguir sin terminar una pasada de cada trabajo periódico de los agentes antes de darlo por
// parado (internal/salud). No hay dos vivas a la vez: mientras siga una, no entra la siguiente. Cada plazo cubre los tres
// intentos y la espera de su cola; sin ninguna pasada en la cola no hay nada que medir.
var PlazoPeriodico = map[string]time.Duration{
	StallAlertArgs{}.Kind():      45 * time.Minute, // hasta 5 min por intento
	SecurityNoticesArgs{}.Kind(): 30 * time.Minute, // preguntas vencidas, cola de agentes y fechas límite
	RunAutomationsArgs{}.Kind():  30 * time.Minute, // issues que se repiten
	FlushMailArgs{}.Kind():       45 * time.Minute, // hasta 10 min por intento
	ExpireCIArgs{}.Kind():        30 * time.Minute,
	TickTasksArgs{}.Kind():       time.Hour, // hasta 10 min por intento
	CleanTasksArgs{}.Kind():      time.Hour, // espera detrás del anterior
}

type periodicDefaults[T river.JobArgs] struct{ river.WorkerDefaults[T] }

// NextRetry implementa river.Worker.
func (periodicDefaults[T]) NextRetry(job *river.Job[T]) time.Time {
	return time.Now().Add(time.Duration(job.Attempt) * periodicWait)
}
