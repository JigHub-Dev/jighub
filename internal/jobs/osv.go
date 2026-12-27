package jobs

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/riverqueue/river"

	"jighub/internal/authz"
)

// Descarga diaria de la base de fallos conocidos de OSV (internal/deps/osv).

// La descarga va en la cola de Código (dos puestos, la misma del cálculo de dependencias): tarda minutos y no puede retrasar al
// rescate ni al correo. Una cola propia dejaría a la web sin su reserva de conexiones (TestLasColasCabenEnElPool).

const (
	// osvEvery es cada cuánto se mira; solo se descarga el ecosistema con más de osvMaxAge sin una descarga buena. Así es
	// diario aunque jighub se reinicie varias veces al día, y el que falló se reintenta a la hora.
	osvEvery  = time.Hour
	osvMaxAge = 23 * time.Hour
	// osvTimeout queda por debajo de la hora a la que River rescata un trabajo «en curso».
	osvTimeout = 50 * time.Minute
)

// OSVSyncer pone al día lo descargado de OSV.
type OSVSyncer interface {
	SyncStale(ctx context.Context, maxAge time.Duration, want []string) (added []string, err error)
}

// WithOSV activa la descarga de OSV. Con nil (JIGHUB_OSV=off) no hay trabajo ni cola y no se descarga nada.
func WithOSV(s OSVSyncer) Option { return func(o *options) { o.osv = s } }

// SyncOSVArgs pide poner al día la base de OSV. Want son ecosistemas que hacen falta ya, sin esperar a la pasada.
type SyncOSVArgs struct {
	Want []string `json:"want,omitempty"`
}

// Kind implementa river.JobArgs.
func (SyncOSVArgs) Kind() string { return "sync_osv" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SyncOSVArgs) InsertOpts() river.InsertOpts {
	o := periodicOpts(QueueCode)
	o.UniqueOpts.ByArgs = true // una petición de un ecosistema no la tapa la pasada en curso
	return o
}

type syncOSVWorker struct {
	periodicDefaults[SyncOSVArgs]
	s OSVSyncer
}

// Timeout: la primera vez baja e ingiere cientos de megas, más que el minuto de River por omisión.
func (*syncOSVWorker) Timeout(*river.Job[SyncOSVArgs]) time.Duration { return osvTimeout }

func (w *syncOSVWorker) Work(ctx context.Context, job *river.Job[SyncOSVArgs]) error {
	if authz.DiskFull() {
		slog.Warn("osv: disco casi lleno; hoy no se descarga")
		return nil
	}
	added, err := w.s.SyncStale(ctx, osvMaxAge, job.Args.Want)
	if len(added) > 0 { // lo que esperaba a esa base se recalcula ya
		if rc, e := river.ClientFromContextSafely[pgx.Tx](ctx); e == nil {
			if _, e := rc.Insert(ctx, DepsSweepArgs{}, nil); e != nil {
				slog.Warn("osv: no se pudo pedir el repaso de dependencias", "error", e)
			}
		}
	}
	return err
}

// WantOSV pide la descarga de los ecosistemas que faltan o se quedaron viejos (deps.Service.Want).
func WantOSV(rc *river.Client[pgx.Tx]) func(context.Context, []string) {
	return func(ctx context.Context, ecosystems []string) {
		insertWantOSV(ctx, rc, ecosystems)
	}
}

func insertWantOSV(ctx context.Context, rc *river.Client[pgx.Tx], ecosystems []string) {
	want := slices.Compact(slices.Sorted(slices.Values(ecosystems)))
	if _, err := rc.Insert(ctx, SyncOSVArgs{Want: want}, nil); err != nil {
		slog.Warn("osv: no se pudo pedir la descarga", "ecosistemas", want, "error", err)
	}
}

func registerOSV(workers *river.Workers, s OSVSyncer) *river.PeriodicJob {
	river.AddWorker(workers, &syncOSVWorker{s: s})
	return river.NewPeriodicJob(river.PeriodicInterval(osvEvery),
		func() (river.JobArgs, *river.InsertOpts) { return SyncOSVArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
