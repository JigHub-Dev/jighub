package jobs

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/authz"
)

type osvFalso struct {
	pedidos []time.Duration
	want    []string
}

func (f *osvFalso) SyncStale(_ context.Context, maxAge time.Duration, want []string) ([]string, error) {
	f.pedidos = append(f.pedidos, maxAge)
	f.want = append(f.want, want...)
	return nil, nil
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
	if err := w.Work(context.Background(), &river.Job[SyncOSVArgs]{Args: SyncOSVArgs{Want: []string{"Go"}}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.want, []string{"Go"}) {
		t.Errorf("lo pedido no llegó a la descarga: %v", f.want)
	}
	o := SyncOSVArgs{}.InsertOpts()
	if !o.UniqueOpts.ByArgs {
		t.Error("una petición de un ecosistema quedaría tapada por la pasada en curso")
	}
	if o.Queue != QueueCode || o.MaxAttempts != periodicAttempts || len(o.UniqueOpts.ByState) != 5 || !late("sync_osv") {
		t.Errorf("opciones: %+v", o)
	}
	// Su cola está entre las que cuentan la sonda de atasco y TestLasColasCabenEnElPool, y con ventana para lo que tarda.
	found := false
	for _, q := range QueueLimits(0) {
		if q.Name == o.Queue {
			found = q.RunningWindow > osvTimeout
		}
	}
	if !found {
		t.Errorf("la cola %q no está en QueueLimits o su ventana no cubre la descarga", o.Queue)
	}
}
