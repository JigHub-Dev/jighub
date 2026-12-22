package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/index"
	"jighub/internal/jigd"
)

// NotesArgs guarda las notas largas de los cambios para poder buscar en ellas.
type NotesArgs struct{}

// Kind implementa river.JobArgs.
func (NotesArgs) Kind() string { return "index_notes" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (NotesArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type notesWorker struct {
	periodicDefaults[NotesArgs]
	pool *pgxpool.Pool
	jd   *jigd.Client
}

func (w *notesWorker) Work(ctx context.Context, _ *river.Job[NotesArgs]) error {
	n, err := index.RefreshNotes(ctx, w.pool, w.jd)
	if n > 0 {
		slog.Info("notas de los cambios guardadas", "cambios", n)
	}
	return err
}

func registerNotes(workers *river.Workers, pool *pgxpool.Pool, jd *jigd.Client) *river.PeriodicJob {
	river.AddWorker(workers, &notesWorker{pool: pool, jd: jd})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return NotesArgs{}, nil }, nil)
}
