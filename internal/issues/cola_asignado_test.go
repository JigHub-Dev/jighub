package issues_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// Tomar de la cola asigna: lo que cuelga de «al asignar» (las reglas de los tableros) tiene que enterarse.
func TestTakingFromTheQueueRunsTheAssignedHook(t *testing.T) {
	e := setup(t)
	var got []int
	e.svc.OnAssigned = func(_ context.Context, _ uuid.UUID, n int) { got = append(got, n) }
	e.queued(t, 1)
	e.take(t, "uno")
	if !slices.Equal(got, []int{1}) {
		t.Fatalf("avisos de asignado: %v", got)
	}
}
