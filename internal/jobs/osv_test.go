package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/authz"
)

type osvFalso struct{ pedidos []time.Duration }

func (f *osvFalso) SyncStale(_ context.Context, maxAge time.Duration) error {
	f.pedidos = append(f.pedidos, maxAge)
	return nil
}

func TestElTrabajoDeOSV(t *testing.T) {
	if authz.DiskFull() {
		t.Skip("el disco está marcado como lleno")
	}
	f := &osvFalso{}
	w := &syncOSVWorker{s: f}
	if err := w.Work(context.Background(), &river.Job[SyncOSVArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(f.pedidos) != 1 || f.pedidos[0] != osvMaxAge {
		t.Fatalf("pidió %v", f.pedidos)
	}
	o := SyncOSVArgs{}.InsertOpts()
	if o.Queue != QueueCode || o.MaxAttempts != periodicAttempts || len(o.UniqueOpts.ByState) != 5 || !late("sync_osv") {
		t.Errorf("opciones: %+v", o)
	}
	// Su cola está entre las que cuentan la sonda de atasco y TestLasColasCabenEnElPool, y con ventana para lo que tarda.
	found := false
	for _, q := range QueueLimits(false, 0) {
		if q.Name == o.Queue {
			found = q.RunningWindow > osvTimeout
		}
	}
	if !found {
		t.Errorf("la cola %q no está en QueueLimits o su ventana no cubre la descarga", o.Queue)
	}
}
