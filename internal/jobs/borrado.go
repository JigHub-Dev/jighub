package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"jighub/internal/audit"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// PurgeTrashArgs elimina lo borrado hace más de conv.PurgeAfter (DECISIONES D25); corre cada hora. Con la eliminación apagada
// (JIGHUB_PURGA=contar, lo que hay por defecto) solo cuenta y lo anota en el registro.
type PurgeTrashArgs struct{}

// Kind identifica el trabajo en la cola.
func (PurgeTrashArgs) Kind() string { return "purge_trash" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (PurgeTrashArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type purgeTrashWorker struct {
	periodicDefaults[PurgeTrashArgs]
	svc *conv.Service
	q   store.Querier
}

// Timeout da margen a una primera pasada con mucho acumulado; lo que no quepa se hace en la siguiente.
func (w *purgeTrashWorker) Timeout(*river.Job[PurgeTrashArgs]) time.Duration { return 10 * time.Minute }

func (w *purgeTrashWorker) Work(ctx context.Context, _ *river.Job[PurgeTrashArgs]) error {
	// Cada eliminación se anota con sus identificadores en la misma transacción: si no se puede anotar, no se elimina.
	rep, err := w.svc.PurgeExpired(ctx, time.Now(), func(ctx context.Context, q store.Querier, c store.ConvComment, ids []uuid.UUID, bytes int64, _ string) error {
		p, err := q.ProjectByID(ctx, c.ProjectID)
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, ActorKind: "system", Action: audit.ConversationPurge, ResourceKind: "project",
			ResourceID: c.ProjectID.String(), Detail: conv.PurgeDetail(c, ids, bytes, "plazo de 30 días vencido")}) // idioma: no
	})
	switch {
	case rep.Comments == 0 && rep.Failed == 0:
	case rep.Enabled:
		slog.Info("lo borrado hace más de 30 días se eliminó", "comentarios", rep.Comments, "proyectos", len(rep.Projects), "bytes", rep.Bytes, "cuota_devuelta", rep.Quota, "fallos", rep.Failed)
	default:
		slog.Info("eliminación de lo borrado apagada (JIGHUB_PURGA=contar): no se tocó nada; se eliminarían", "comentarios", rep.Comments, "proyectos", len(rep.Projects), "bytes", rep.Bytes, "cuota_a_devolver", rep.Quota)
	}
	return err
}

// WithPurge activa el barrido de lo borrado. Que elimine o solo cuente lo decide svc.PurgeEnabled.
func WithPurge(svc *conv.Service) Option { return func(o *options) { o.purge = svc } }

func registerPurge(workers *river.Workers, svc *conv.Service, q store.Querier) *river.PeriodicJob {
	river.AddWorker(workers, &purgeTrashWorker{svc: svc, q: q})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return PurgeTrashArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
