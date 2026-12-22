package jobs

import (
	"context"
	"log/slog"
	"time"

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
	SyncStale(ctx context.Context, maxAge time.Duration) error
}

// WithOSV activa la descarga de OSV. Con nil (JIGHUB_OSV=off) no hay trabajo ni cola y no se descarga nada.
func WithOSV(s OSVSyncer) Option { return func(o *options) { o.osv = s } }

// SyncOSVArgs pide poner al día la base de OSV.
type SyncOSVArgs struct{}

// Kind implementa river.JobArgs.
func (SyncOSVArgs) Kind() string { return "sync_osv" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SyncOSVArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type syncOSVWorker struct {
	periodicDefaults[SyncOSVArgs]
	s OSVSyncer
}

// Timeout: la primera vez baja e ingiere cientos de megas, más que el minuto de River por omisión.
func (*syncOSVWorker) Timeout(*river.Job[SyncOSVArgs]) time.Duration { return osvTimeout }

func (w *syncOSVWorker) Work(ctx context.Context, _ *river.Job[SyncOSVArgs]) error {
	if authz.DiskFull() {
		slog.Warn("osv: disco casi lleno; hoy no se descarga")
		return nil
	}
	return w.s.SyncStale(ctx, osvMaxAge)
}

func registerOSV(workers *river.Workers, s OSVSyncer) *river.PeriodicJob {
	river.AddWorker(workers, &syncOSVWorker{s: s})
	return river.NewPeriodicJob(river.PeriodicInterval(osvEvery),
		func() (river.JobArgs, *river.InsertOpts) { return SyncOSVArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
