package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// SecurityNoticesArgs avisa de los hechos de seguridad de cuentas anotados en la auditoría y de las solicitudes de
// aplicaciones que esperan a un dueño, borra los correos de seguridad viejos y revisa los avisos de filtros guardados
// (filtros.go).
type SecurityNoticesArgs struct{}

// Kind identifica el trabajo en la cola.
func (SecurityNoticesArgs) Kind() string { return "security_notices" }

// InsertOpts: la cola del correo.
func (SecurityNoticesArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueMail) }

type securityNoticesWorker struct {
	periodicDefaults[SecurityNoticesArgs]
	hub *notify.Hub
	q   store.Querier
	// alerts son los avisos de la instalación a quien la administra (alertas.go); nil: ninguno.
	alerts *AdminAlerts
	queue  QueueSweeper
}

// QueueSweeper devuelve a la cola de agentes lo que pasó su plazo.
type QueueSweeper interface {
	SweepQueue(ctx context.Context) error
}

// WithQueueSweep hace que esa pasada devuelva lo caducado de la cola de agentes aunque nadie la consulte. Va dentro de este
// trabajo, y no en uno nuevo, para que la versión anterior no se quede con un tipo que no conoce.
func WithQueueSweep(q QueueSweeper) Option { return func(o *options) { o.queueSweep = q } }

func (w *securityNoticesWorker) Work(ctx context.Context, _ *river.Job[SecurityNoticesArgs]) error {
	// Delante: lo que sigue puede fallar, y eso es justo lo que hay que contar.
	checkAdmins(ctx, w.alerts)
	if _, err := w.hub.PublishSecurity(ctx); err != nil {
		return err
	}
	if _, err := w.hub.PublishAppRequests(ctx); err != nil {
		return err
	}
	if err := w.hub.PurgeSecurityMails(ctx); err != nil {
		return err
	}
	// Las preguntas de agentes que pasaron su plazo apagan aquí sus avisos, también si nadie vuelve a mirarlas.
	if err := w.q.QuestionsExpire(ctx, store.QuestionsExpireParams{Now: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		slog.WarnContext(ctx, "preguntas: no se pudieron caducar", "error", err)
	}
	if w.queue != nil {
		if err := w.queue.SweepQueue(ctx); err != nil {
			slog.WarnContext(ctx, "cola de agentes: no se pudo devolver lo caducado", "error", err)
		}
	}
	// Los filtros van detrás y su fallo solo se anota: repetir el trabajo entero por ellos no arregla nada.
	if _, err := FilterAlerts(ctx, w.q, w.hub, time.Now()); err != nil {
		slog.WarnContext(ctx, "filtros: no se pudieron revisar los avisos", "error", err)
	}
	return nil
}

// WithSecurityNotices activa los avisos de seguridad de cuenta (bandeja y correo) y hace durable el reparto de todo lo que
// publica h: su trabajo se guarda con el evento.
func WithSecurityNotices(h *notify.Hub) Option { return func(o *options) { o.hub = h } }

func registerSecurityNotices(workers *river.Workers, h *notify.Hub, q store.Querier, alerts *AdminAlerts, sweep QueueSweeper) *river.PeriodicJob {
	river.AddWorker(workers, &securityNoticesWorker{hub: h, q: q, alerts: alerts, queue: sweep})
	return river.NewPeriodicJob(
		river.PeriodicInterval(30*time.Second),
		func() (river.JobArgs, *river.InsertOpts) { return SecurityNoticesArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)
}
