package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"jighub/internal/auditstream"
)

// Envío continuo de la auditoría (internal/auditstream). Tiene cola propia: un destino lento no retrasa nada más. El envío
// no retiene conexiones a la base mientras habla con el destino.
const (
	QueueAudit   = "auditoria"
	auditWorkers = 4
	auditEvery   = 30 * time.Second
	// auditTimeout sobra para un trabajo: el servicio no empieza lotes pasados unos segundos (auditstream.Service.Budget).
	auditTimeout = 2 * time.Minute
)

// AuditTickArgs busca quién tiene algo que enviar; lo dispara el reloj de River.
type AuditTickArgs struct{}

// Kind identifica el trabajo en la cola.
func (AuditTickArgs) Kind() string { return "audit_stream_tick" }

// InsertOpts le da la primera prioridad: el reparto no espera detrás de los envíos encolados.
func (AuditTickArgs) InsertOpts() river.InsertOpts {
	o := periodicOpts(QueueAudit)
	o.Priority = 1
	return o
}

// AuditSendArgs manda lo pendiente de los destinos de una organización. OrgID es el cero en los de la instalación.
type AuditSendArgs struct {
	OrgID uuid.UUID `json:"org_id"`
}

// Kind identifica el trabajo en la cola.
func (AuditSendArgs) Kind() string { return "audit_stream_send" }

// InsertOpts deja uno vivo por organización: así ninguna ocupa más de un puesto, y los lotes salen de uno en uno y en orden.
func (AuditSendArgs) InsertOpts() river.InsertOpts {
	o := periodicOpts(QueueAudit)
	o.UniqueOpts.ByArgs = true
	o.Priority = 2
	return o
}

type auditTickWorker struct {
	periodicDefaults[AuditTickArgs]
	s *auditstream.Service
}

func (w *auditTickWorker) Work(ctx context.Context, _ *river.Job[AuditTickArgs]) error {
	// Aunque falle un recorte, lo que hay que mandar se reparte; el error queda en el trabajo.
	due, dueErr := w.s.Due(ctx)
	if len(due) == 0 {
		return dueErr
	}
	params := make([]river.InsertManyParams, len(due))
	for i, org := range due {
		var args AuditSendArgs
		if org != nil {
			args.OrgID = *org
		}
		params[i] = river.InsertManyParams{Args: args}
	}
	_, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params)
	return errors.Join(dueErr, err)
}

type auditSendWorker struct {
	periodicDefaults[AuditSendArgs]
	s *auditstream.Service
}

// Timeout implementa river.Worker.
func (*auditSendWorker) Timeout(*river.Job[AuditSendArgs]) time.Duration { return auditTimeout }

func (w *auditSendWorker) Work(ctx context.Context, job *river.Job[AuditSendArgs]) error {
	var org *uuid.UUID
	if job.Args.OrgID != uuid.Nil {
		org = &job.Args.OrgID
	}
	return w.s.SendScope(ctx, org)
}

// WithAuditStreams activa el envío continuo de la auditoría.
func WithAuditStreams(s *auditstream.Service) Option { return func(o *options) { o.audit = s } }

func registerAudit(workers *river.Workers, s *auditstream.Service) *river.PeriodicJob {
	river.AddWorker(workers, &auditTickWorker{s: s})
	river.AddWorker(workers, &auditSendWorker{s: s})
	return river.NewPeriodicJob(river.PeriodicInterval(auditEvery),
		func() (river.JobArgs, *river.InsertOpts) { return AuditTickArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
