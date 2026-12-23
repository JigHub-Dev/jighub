package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// PublishReleasesArgs publica los borradores de versión cuya hora llegó; el reloj lo pide cada minuto.
type PublishReleasesArgs struct{}

// Kind identifica el trabajo en la cola.
func (PublishReleasesArgs) Kind() string { return "publish_scheduled_releases" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (PublishReleasesArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

// ReleasePublisher publica lo programado (web.Server).
type ReleasePublisher interface {
	RunScheduledReleases(ctx context.Context) error
}

type publishReleasesWorker struct {
	periodicDefaults[PublishReleasesArgs]
	p ReleasePublisher
}

// Timeout: resumir una versión y poner su marcador esperan a jig.
func (*publishReleasesWorker) Timeout(*river.Job[PublishReleasesArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *publishReleasesWorker) Work(ctx context.Context, _ *river.Job[PublishReleasesArgs]) error {
	return w.p.RunScheduledReleases(ctx)
}

func registerScheduledReleases(workers *river.Workers, p ReleasePublisher) *river.PeriodicJob {
	river.AddWorker(workers, &publishReleasesWorker{p: p})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return PublishReleasesArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// WithScheduledReleases activa la publicación de versiones a una hora.
func WithScheduledReleases(p ReleasePublisher) Option {
	return func(o *options) { o.publishes = p }
}
