package conv_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// medidor cuenta lo que se devuelve al borrar.
type medidor struct{ devuelto atomic.Int64 }

func (m *medidor) Charge(context.Context, *store.Queries, uuid.UUID, uuid.UUID, string, int) error {
	return nil
}
func (m *medidor) Stored(context.Context, *store.Queries, uuid.UUID, int) error { return nil }
func (m *medidor) Release(_ context.Context, _ *store.Queries, _, _ uuid.UUID, n int) error {
	m.devuelto.Add(int64(n))
	return nil
}
func (m *medidor) Move(_ context.Context, _ *store.Queries, _, _, _ uuid.UUID, out, _ int) error {
	m.devuelto.Add(int64(out))
	return nil
}

// Borrar a la vez el mismo borrador devuelve su cuota una sola vez: si no, unos cuantos clics dejan el contador del proyecto a
// cero y se saltan sus topes.
func TestBorrarALaVezDevuelveLaCuotaUnaVez(t *testing.T) {
	e := setup(t)
	m := &medidor{}
	e.svc.Meter = m
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")

	c, err := e.svc.AddComment(ctx, sub, ana, lineIn("un texto que se cuenta una vez"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var borrados atomic.Int64
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e.svc.DeleteComment(ctx, c.ID, ana) == nil {
				borrados.Add(1)
			}
		}()
	}
	wg.Wait()
	if want := int64(len(c.Body) + len(c.AnchorCtx)); borrados.Load() != 1 || m.devuelto.Load() != want {
		t.Fatalf("borrados = %d, devuelto = %d, se esperaban 1 y %d", borrados.Load(), m.devuelto.Load(), want)
	}
}
