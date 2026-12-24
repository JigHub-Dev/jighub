package jigd

import (
	"context"
	"sync/atomic"
	"testing"
)

// `jig push` enlaza el proyecto sin pasar por jighub: un «no» guardado no vale para quien pregunta por ese proyecto, y lo que
// conteste jig queda para los demás.
func TestElNoGuardadoNoTapaUnaSubida(t *testing.T) {
	var linked atomic.Bool
	c := fakeJigd(t, func(op string, _ map[string]any) (any, *Error) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{CapHistoryPush}}, nil
		case "push_state":
			if linked.Load() {
				return map[string]any{"linked_origin": "origen"}, nil
			}
		}
		return map[string]any{}, nil
	})
	ctx := context.Background()
	if c.ReceiveOnly(ctx, "app") {
		t.Fatal("sin subida no está enlazado")
	}
	linked.Store(true)
	if c.ReceiveOnly(ctx, "app") {
		t.Fatal("el dato guardado dura")
	}
	if !c.ReceiveOnlyNow(ctx, "app") || !c.ReceiveOnly(ctx, "app") {
		t.Fatal("tras la subida se pregunta otra vez y queda guardado")
	}
}
