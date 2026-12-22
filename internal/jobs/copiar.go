package jobs

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/jigd"
)

// QueueCopy es la cola de las copias de proyecto (derivar) que no pudieron hacerse al momento. Dos a la vez: jig admite pocas en
// todo el servidor y una persona en espera no debe quitarle el sitio a las demás.
const (
	QueueCopy   = "derivar"
	copyWorkers = 2
	// Una copia en la cola se rinde pasado copyMaxWait o tras copyMaxTries intentos; con un Busy sin motivo, tras
	// copyMaxUnexplained (así contesta jig, para siempre, si el origen no abre).
	copyMaxWait        = 2 * time.Hour
	copyMaxTries       = 100
	copyMaxUnexplained = 5
	// La espera dobla desde copyFirstWait hasta copyLongestWait.
	copyFirstWait   = 5 * time.Second
	copyLongestWait = 2 * time.Minute
	// Lo más que se le cree a jig cuando pide esperar, como con los demás rechazos (jigd.Limited).
	copyMaxRetryAfter = 5 * time.Minute
)

// CopyArgs pide una copia. Solo `by` cuenta para no repetir: cada persona tiene como mucho una esperando.
type CopyArgs struct {
	By        uuid.UUID `json:"by" river:"unique"`
	Origin    uuid.UUID `json:"origin_id"`
	TargetOrg uuid.UUID `json:"target_org_id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	OriginTx  int64     `json:"origin_tx"`
	NoNotes   bool      `json:"no_notes"`
	IP        string    `json:"ip"`
	// SessionID es la sesión web que la pidió (sessions.id, que no cambia al rotar su token): si se cierra, o «exigir SSO» ya no la
	// admite, la copia no sale.
	SessionID uuid.UUID `json:"session_id"`
}

// Kind identifica el trabajo en la cola.
func (CopyArgs) Kind() string { return "copy_project" }

// InsertOpts: cola propia, 3 intentos y sin duplicar mientras la persona tenga una viva. Esperar turno no gasta intentos.
func (CopyArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueCopy, MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// CopyResult es cómo acabó una copia de la cola (la ruta del derivado o por qué no se hizo) o, mientras espera, cuántos
// intentos lleva.
type CopyResult struct {
	URL         string `json:"url,omitempty"`
	Error       string `json:"error,omitempty"`
	Tries       int    `json:"tries,omitempty"`
	Unexplained int    `json:"unexplained,omitempty"`
}

// CopyWait pide volver a intentar una copia: After es lo que pide jig (0 si no lo dice) y Unexplained, que no dijo por qué.
type CopyWait struct {
	After       time.Duration
	Unexplained bool
}

// Copier hace una copia de la cola (lo cumple la capa web, que sabe quién puede derivar). wait != nil pide volver a intentarlo.
type Copier interface {
	RunCopy(ctx context.Context, args CopyArgs) (res CopyResult, wait *CopyWait, err error)
}

type copyWorker struct {
	river.WorkerDefaults[CopyArgs]
	c Copier
}

// Timeout: jig puede tardar minutos en copiar un proyecto grande.
func (*copyWorker) Timeout(*river.Job[CopyArgs]) time.Duration { return 10 * time.Minute }

func (w *copyWorker) Work(ctx context.Context, job *river.Job[CopyArgs]) error {
	res, wait, err := w.c.RunCopy(ctx, job.Args)
	if err != nil {
		return err
	}
	if wait != nil {
		var before CopyResult
		_ = json.Unmarshal(job.Output(), &before) // la primera vez no hay nada anotado
		next, pause := nextCopyTry(before, *wait, time.Since(job.CreatedAt))
		if err := river.RecordOutput(ctx, next); err != nil || next.Error != "" {
			return err
		}
		return river.JobSnooze(pause)
	}
	return river.RecordOutput(ctx, res)
}

// nextCopyTry decide qué hacer con una copia que hay que repetir: cuánto esperar (creciendo y con algo de azar, para que varias
// no vuelvan a la vez) o, en next.Error, por qué se rinde.
func nextCopyTry(before CopyResult, wait CopyWait, age time.Duration) (next CopyResult, pause time.Duration) {
	next = CopyResult{Tries: before.Tries + 1, Unexplained: before.Unexplained}
	if wait.Unexplained {
		next.Unexplained++
	}
	switch {
	case next.Unexplained >= copyMaxUnexplained:
		return CopyResult{Error: "jig no pudo abrir el proyecto de origen para copiarlo y no dijo por qué. No se creó nada; prueba más tarde."}, 0
	case next.Tries >= copyMaxTries || age >= copyMaxWait:
		return CopyResult{Error: "El servidor siguió ocupado con otras copias. No se creó nada; vuelve a pedirla más tarde."}, 0
	}
	pause = min(copyFirstWait<<min(next.Tries-1, 10), copyLongestWait)
	return next, jigd.Jitter(max(pause, min(wait.After, copyMaxRetryAfter)))
}

// CopyQueueLimit es la cola de copias para la sonda de atasco: solo existe con WithCopies, por eso no va en QueueLimits.
func CopyQueueLimit() QueueLimit {
	return QueueLimit{Name: QueueCopy, MaxWorkers: copyWorkers, RunningWindow: 15 * time.Minute}
}

// WithCopies activa la cola de copias de proyecto.
func WithCopies(c Copier) Option { return func(o *options) { o.copies = c } }
