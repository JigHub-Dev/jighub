package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/notify"
)

// SecurityNoticesArgs avisa de los hechos de seguridad de cuentas anotados en la auditoría y de las solicitudes de
// aplicaciones que esperan a un dueño, y borra los correos de seguridad viejos.
type SecurityNoticesArgs struct{}

// Kind identifica el trabajo en la cola.
func (SecurityNoticesArgs) Kind() string { return "security_notices" }

// InsertOpts: la cola del correo.
func (SecurityNoticesArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueMail) }

type securityNoticesWorker struct {
	periodicDefaults[SecurityNoticesArgs]
	hub *notify.Hub
}

func (w *securityNoticesWorker) Work(ctx context.Context, _ *river.Job[SecurityNoticesArgs]) error {
	if _, err := w.hub.PublishSecurity(ctx); err != nil {
		return err
	}
	if _, err := w.hub.PublishAppRequests(ctx); err != nil {
		return err
	}
	return w.hub.PurgeSecurityMails(ctx)
}

// WithSecurityNotices activa los avisos de seguridad de cuenta (bandeja y correo) y hace durable el reparto de todo lo que
// publica h: su trabajo se guarda con el evento.
func WithSecurityNotices(h *notify.Hub) Option { return func(o *options) { o.hub = h } }

func registerSecurityNotices(workers *river.Workers, h *notify.Hub) *river.PeriodicJob {
	river.AddWorker(workers, &securityNoticesWorker{hub: h})
	return river.NewPeriodicJob(
		river.PeriodicInterval(30*time.Second),
		func() (river.JobArgs, *river.InsertOpts) { return SecurityNoticesArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)
}
