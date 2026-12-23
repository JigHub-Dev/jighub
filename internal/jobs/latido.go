package jobs

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Todo trabajo que pueda correr mucho rato, pesar en memoria o impedir el siguiente mientras está en curso (periodico.go)
// deja un latido. River no rescata uno «en curso» hasta pasada una hora: el que deja de latir vuelve a la cola a los pocos
// minutos. Si jighub muere con él varias veces (maxCaidas) se aparta, y durante caidaPausa no se vuelve a intentar.
var latidoKinds = []string{ImportProjectArgs{}.Kind(), MigrateArgs{}.Kind(), BringAccountArgs{}.Kind(), MirrorSyncArgs{}.Kind(), CopyArgs{}.Kind(), ScanSecretsArgs{}.Kind(),
	ExportIssuesArgs{}.Kind(), SweepExportsArgs{}.Kind(), LoadIssuesArgs{}.Kind(), SweepLoadsArgs{}.Kind(),
	ExportProjectArgs{}.Kind(), SweepProjectExportsArgs{}.Kind(),
	TickTasksArgs{}.Kind(), CleanTasksArgs{}.Kind(),
	SyncOSVArgs{}.Kind(), DepsArgs{}.Kind(), DepsSweepArgs{}.Kind(), PushMirrorArgs{}.Kind(), PushTickArgs{}.Kind(),
	ExpiryNoticesArgs{}.Kind(), RetireAccessArgs{}.Kind(), UpdateCheckArgs{}.Kind(), FreezeSyncArgs{}.Kind()}

// latidoNuevos son los que la versión anterior trabaja sin latir: durante una subida, sin latido anotado no se rescatan.
var latidoNuevos = []string{
	RefreshTrunkArgs{}.Kind(), RefreshAllArgs{}.Kind(), IndexCodeArgs{}.Kind(), IndexSymbolsArgs{}.Kind(), BlameFileArgs{}.Kind(),
	FlushMailArgs{}.Kind(), SecurityNoticesArgs{}.Kind(), PurgeWebhooksArgs{}.Kind(), SweepImportsArgs{}.Kind(),
	SweepMigrationsArgs{}.Kind(), MirrorTickArgs{}.Kind(), SweepSpaceArgs{}.Kind(), ProjectOrgsArgs{}.Kind(),
	ExpireCIArgs{}.Kind(), PurgeTrashArgs{}.Kind(), SweepOrphansArgs{}.Kind(), SendPushArgs{}.Kind(), RunAutomationsArgs{}.Kind(),
	AuditTickArgs{}.Kind(), AuditSendArgs{}.Kind(),
}

const (
	latidoCada  = 20 * time.Second
	latidoMudo  = 3 * time.Minute
	revisarCada = time.Minute
	maxCaidas   = 3
	caidaPausa  = time.Hour
)

type latidoMiddleware struct {
	river.MiddlewareDefaults
	pool *pgxpool.Pool
}

func (m *latidoMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	if !late(job.Kind) {
		return doInner(ctx)
	}
	if err := m.apartado(ctx, job); err != nil {
		return err
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	latir := func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := m.pool.Exec(c, `UPDATE river_job SET metadata = jsonb_set(metadata, '{latido}', to_jsonb(extract(epoch FROM now()))) WHERE id = $1`, job.ID); err != nil {
			slog.Warn("trabajos: no se pudo anotar el latido", "trabajo", job.ID, "error", err)
		}
	}
	latir()
	go func() {
		defer close(done)
		t := time.NewTicker(latidoCada)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				latir()
			}
		}
	}()
	defer func() { close(stop); <-done }()
	return doInner(ctx)
}

func late(kind string) bool {
	return slices.Contains(latidoKinds, kind) || slices.Contains(latidoNuevos, kind)
}

// apartado frena un trabajo igual a uno que ya se apartó por tumbar el proceso: el reloj o una página lo vuelven a pedir y
// caería otra vez. Los de autoría, índice y símbolos se cancelan (se piden de nuevo cada poco); los demás esperan aplazados,
// ocupando su sitio para que no entre otro.
func (m *latidoMiddleware) apartado(ctx context.Context, job *rivertype.JobRow) error {
	var since *time.Time
	if err := m.pool.QueryRow(ctx, `SELECT max(finalized_at) FROM river_job
WHERE kind = $1 AND state = 'discarded' AND args = $2::jsonb AND id <> $3 AND (metadata->>'caidas')::int >= $4
  AND finalized_at > now() - make_interval(secs => $5)`, job.Kind, string(job.EncodedArgs), job.ID, maxCaidas, caidaPausa.Seconds()).Scan(&since); err != nil {
		return err
	}
	if since == nil {
		return nil
	}
	switch job.Kind {
	case BlameFileArgs{}.Kind(), IndexCodeArgs{}.Kind(), IndexSymbolsArgs{}.Kind():
		return river.JobCancel(errors.New("apartado: un trabajo igual tumbó el proceso hace poco"))
	}
	return river.JobSnooze(max(time.Until(since.Add(caidaPausa)), time.Second))
}

// RescueSilentArgs devuelve a la cola los trabajos que dejaron de latir.
type RescueSilentArgs struct{}

// Kind implementa river.JobArgs.
func (RescueSilentArgs) Kind() string { return "rescue_silent" }

// InsertOpts: sin unicidad, para que uno huérfano no impida el siguiente.
func (RescueSilentArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueCare, MaxAttempts: 1}
}

type rescueSilentWorker struct {
	river.WorkerDefaults[RescueSilentArgs]
	pool *pgxpool.Pool
}

func (w *rescueSilentWorker) Work(ctx context.Context, _ *river.Job[RescueSilentArgs]) error {
	_, err := rescueSilent(ctx, w.pool, latidoMudo)
	return err
}

// rescueSilent marca como reintentables los trabajos en curso sin latido desde hace más de mudo (o descarta los que ya van por
// maxCaidas) y devuelve cuántos tocó. Cuenta lo más reciente entre el latido y el arranque: un trabajo aplazado conserva el
// latido del intento anterior hasta que anota el suyo.
func rescueSilent(ctx context.Context, pool *pgxpool.Pool, mudo time.Duration) (int, error) {
	rows, err := pool.Query(ctx, `UPDATE river_job SET
  state = (CASE WHEN coalesce((metadata->>'caidas')::int, 0) + 1 >= $4 THEN 'discarded' ELSE 'retryable' END)::river_job_state,
  finalized_at = CASE WHEN coalesce((metadata->>'caidas')::int, 0) + 1 >= $4 THEN now() END,
  metadata = jsonb_set(metadata, '{caidas}', to_jsonb(coalesce((metadata->>'caidas')::int, 0) + 1)),
  scheduled_at = now(), max_attempts = greatest(max_attempts, attempt + 1)
WHERE state = 'running' AND (kind = ANY($1) OR kind = ANY($3) AND metadata ? 'latido')
  AND greatest((metadata->>'latido')::float8, extract(epoch FROM attempted_at)::float8) < extract(epoch FROM now())::float8 - $2
RETURNING kind, coalesce(args->>'mirror_id', ''), state = 'discarded'`, latidoKinds, mudo.Seconds(), latidoNuevos, maxCaidas)
	if err != nil {
		return 0, err
	}
	var mirrors, broken []string
	n := 0
	for rows.Next() {
		var kind, mirror string
		var discarded bool
		if err := rows.Scan(&kind, &mirror, &discarded); err != nil {
			rows.Close()
			return n, err
		}
		n++
		if mirror != "" {
			mirrors = append(mirrors, mirror)
		}
		if discarded {
			if mirror != "" {
				broken = append(broken, mirror)
			}
			slog.Error("trabajos: se aparta uno que tumbó el proceso varias veces", "tipo", kind, "veces", maxCaidas)
		} else {
			slog.Info("trabajos: vuelve a la cola uno que dejó de latir", "tipo", kind)
		}
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	if len(mirrors) > 0 { // la reserva de la corrida muerta impediría la nueva
		if _, err = pool.Exec(ctx, `UPDATE project_mirrors SET running_since = NULL WHERE id = ANY($1::uuid[])`, mirrors); err != nil {
			return n, err
		}
		// El envío saliente (espejo_saliente.go) usa el mismo argumento: sus ids no se cruzan con los de arriba.
		if _, err = pool.Exec(ctx, `UPDATE project_push_mirrors SET running_since = NULL WHERE id = ANY($1::uuid[])`, mirrors); err != nil {
			return n, err
		}
	}
	if len(broken) > 0 { // como una corrida fallida: se ve en el espejo y espera a su próximo turno
		_, err = pool.Exec(ctx, `UPDATE project_mirrors SET error = 'La sincronización detuvo el servidor varias veces y se apartó.', updated_at = now(),
  next_run_at = now() + make_interval(secs => interval_secs) WHERE id = ANY($1::uuid[])`, broken)
	}
	return n, err
}
