package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
)

// ReviewRemindersArgs recuerda las revisiones de propuestas que llevan días quietas (internal/proposals/recordar_revision.go);
// lo dispara el reloj cada hora y solo alcanza a los proyectos que lo tengan encendido. La misma pasada repasa las discusiones
// paradas, también si nadie abre su lista (las propuestas no): va aquí, y no en un trabajo nuevo, para que la versión anterior no
// se quede con un tipo que no conoce.
type ReviewRemindersArgs struct{}

// Kind identifica el trabajo en la cola.
func (ReviewRemindersArgs) Kind() string { return "proposal_review_reminders" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (ReviewRemindersArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueMail) }

// ReviewReminder manda los recordatorios que tocan y cierra lo parado (lo cumple la capa web).
type ReviewReminder interface {
	RemindPendingReviews(ctx context.Context) (int, error)
	SweepStaleDiscussions(ctx context.Context) error
}

// WithReviewReminders activa el recordatorio de revisiones pendientes.
func WithReviewReminders(r ReviewReminder) Option { return func(o *options) { o.reminder = r } }

type reviewRemindersWorker struct {
	periodicDefaults[ReviewRemindersArgs]
	r ReviewReminder
}

func (w *reviewRemindersWorker) Work(ctx context.Context, _ *river.Job[ReviewRemindersArgs]) error {
	n, err := w.r.RemindPendingReviews(ctx)
	if n > 0 {
		slog.Info("recordatorios de revisiones pendientes", "cuántos", n)
	}
	// Su fallo solo se anota: repetir los recordatorios por él no arregla nada.
	if serr := w.r.SweepStaleDiscussions(ctx); serr != nil {
		slog.WarnContext(ctx, "discusiones paradas: no se pudieron repasar", "error", serr)
	}
	return err
}

func registerReviewReminders(workers *river.Workers, r ReviewReminder) *river.PeriodicJob {
	river.AddWorker(workers, &reviewRemindersWorker{r: r})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return ReviewRemindersArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
