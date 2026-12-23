package jobs

// Lo que la base pide hacer en jigd al quitar un acceso. Los cortes (`jigd_cortes`) los manda internal/cortejigd cada segundo;
// este trabajo se encola con cada apunte para que un fallo se reintente y se vea en `jighub admin colas`. La cuarentena,
// además, congela el proyecto. El permiso ya está quitado en jighub: esto solo adelanta lo que caducaría en 5 minutos.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/accounts"
	"jighub/internal/jigd"
)

// QueueRevoke es la cola de las revocaciones, para que nada las retrase.
const QueueRevoke = "cortes"

const (
	revokeWorkers = 1
	// revokeAttempts a revokeWait cada uno cubren los 5 minutos de un token y acaban antes de que el apunte se tire (10).
	revokeAttempts = 30
	revokeWait     = 10 * time.Second
	// La cuarentena sigue importando mucho después: la espera crece hasta 5 minutos, cerca de un día en total.
	quarantineAttempts = 300
)

// CutSender manda los cortes apuntados; lo cumple *cortejigd.Cortes.
type CutSender interface {
	Pasar(ctx context.Context) error
}

// WithCuts da a la cola quien manda los cortes.
func WithCuts(c CutSender) Option { return func(o *options) { o.cuts = c } }

// RevokeJigdArgs pide mandar lo que haya apuntado. Lo encola un disparador de `jigd_cortes`.
type RevokeJigdArgs struct{}

// Kind implementa river.JobArgs.
func (RevokeJigdArgs) Kind() string { return "jigd_revoke" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RevokeJigdArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueRevoke, MaxAttempts: revokeAttempts}
}

// QuarantineJigdArgs pide igualar en jig la cuarentena de un proyecto, tal como esté al ejecutarse.
type QuarantineJigdArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
}

// Kind implementa river.JobArgs.
func (QuarantineJigdArgs) Kind() string { return "jigd_quarantine" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (QuarantineJigdArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueRevoke, MaxAttempts: quarantineAttempts}
}

type revokeJigdWorker struct {
	river.WorkerDefaults[RevokeJigdArgs]
	cuts CutSender
}

// NextRetry implementa river.Worker.
func (*revokeJigdWorker) NextRetry(*river.Job[RevokeJigdArgs]) time.Time {
	return time.Now().Add(revokeWait)
}

func (w *revokeJigdWorker) Work(ctx context.Context, _ *river.Job[RevokeJigdArgs]) error {
	if w.cuts == nil {
		return nil
	}
	return w.cuts.Pasar(ctx)
}

type quarantineJigdWorker struct {
	river.WorkerDefaults[QuarantineJigdArgs]
	db *pgxpool.Pool
	jd *jigd.Client
}

// NextRetry implementa river.Worker.
func (*quarantineJigdWorker) NextRetry(job *river.Job[QuarantineJigdArgs]) time.Time {
	return time.Now().Add(min(time.Duration(job.Attempt)*revokeWait, 5*time.Minute))
}

func (w *quarantineJigdWorker) Work(ctx context.Context, job *river.Job[QuarantineJigdArgs]) error {
	if w.jd == nil {
		return nil
	}
	var name string
	var skip, closed bool
	// Varias filas pueden apuntar al mismo proyecto de jig: sigue congelado mientras alguna esté en cuarentena.
	err := w.db.QueryRow(ctx, `SELECT p.jigd_project, p.jigd_doubt_ms IS NOT NULL OR p.jigd_unlinked_name IS NOT NULL,
		EXISTS (SELECT 1 FROM projects o WHERE o.jigd_project = p.jigd_project AND o.quarantined_at IS NOT NULL)
		FROM projects p WHERE p.id = $1`, job.Args.ProjectID).Scan(&name, &skip, &closed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// En duda o desligada, ese nombre en jig puede ser de otro proyecto.
	if skip || accounts.Replaced(name) {
		return nil
	}
	err = w.jd.SyncQuarantine(ctx, name, closed)
	var e *jigd.Error
	if errors.As(err, &e) && e.Code == jigd.CodeOutdated {
		slog.WarnContext(ctx, "jigd no congela: la cuarentena solo la aplica jighub", "proyecto", name, "error", err)
		return river.JobCancel(err)
	}
	return err
}

func registerRevocation(workers *river.Workers, pool *pgxpool.Pool, jd *jigd.Client, cuts CutSender) {
	river.AddWorker(workers, &revokeJigdWorker{cuts: cuts})
	river.AddWorker(workers, &quarantineJigdWorker{db: pool, jd: jd})
}
