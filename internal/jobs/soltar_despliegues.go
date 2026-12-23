package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// DeploymentTickArgs es la pasada de los despliegues (internal/deployments): avisa de los que ya pueden empezar.
type DeploymentTickArgs struct{}

// Kind implementa river.JobArgs.
func (DeploymentTickArgs) Kind() string { return "deployment_tick" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (DeploymentTickArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

// DeploymentTicker es lo que hace la pasada; lo cumple *web.Server.
type DeploymentTicker interface {
	TickDeployments(ctx context.Context) error
}

// WithDeploymentTick activa la pasada.
func WithDeploymentTick(t DeploymentTicker) Option { return func(o *options) { o.deployTick = t } }

type deploymentTickWorker struct {
	periodicDefaults[DeploymentTickArgs]
	t DeploymentTicker
}

func (w *deploymentTickWorker) Work(ctx context.Context, _ *river.Job[DeploymentTickArgs]) error {
	return w.t.TickDeployments(ctx)
}

func registerDeploymentTick(workers *river.Workers, t DeploymentTicker) *river.PeriodicJob {
	river.AddWorker(workers, &deploymentTickWorker{t: t})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return DeploymentTickArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
