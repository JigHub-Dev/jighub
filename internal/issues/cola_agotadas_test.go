package issues_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"jighub/internal/issues"
)

func TestRetryExhausted(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 2)
	// #1 agota sus intentos; #2 se queda libre.
	for _, name := range []string{"uno", "dos", "tres"} {
		if got := e.take(t, name); got == nil || got.Issue.Number != 1 {
			t.Fatalf("%s: %+v", name, got)
		}
		e.release(t, 1, name, "reiniciar", "sigue igual")
	}
	res, err := e.svc.RetryExhausted(ctx, e.cp, []int{2, 1, 1, 9}, e.ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Done, []int{1}) || !slices.Equal(res.Skipped, []int{2}) || len(res.Failed) != 1 || !errors.Is(res.Failed[9], issues.ErrNotQueued) {
		t.Fatalf("devolver: %+v", res)
	}
	// Vuelve a repartirse y quien lo toma recibe lo que ya se intentó.
	if got := e.take(t, "cuatro"); got == nil || got.Issue.Number != 1 || len(got.Attempts) != 3 {
		t.Fatalf("tras devolver: %+v", got)
	}
	// No hay «todos».
	if _, err := e.svc.RetryExhausted(ctx, e.cp, nil, e.ana.ID); !errors.Is(err, issues.ErrQueueRetry) {
		t.Fatalf("sin números: %v", err)
	}
}
