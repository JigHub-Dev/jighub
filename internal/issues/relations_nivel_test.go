package issues_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Un sub-issue que no cabe en los niveles permitidos no deja un issue suelto.
func TestCreateChildBeyondDepthOpensNothing(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	open(t, e, issues.MaxDepth)
	for n := 2; n <= issues.MaxDepth; n++ {
		if err := e.svc.SetParent(ctx, e.cp, n, ana, n-1); err != nil {
			t.Fatalf("nivel %d: %v", n, err)
		}
	}
	if _, err := e.svc.CreateChild(ctx, e.cp, issues.MaxDepth, ana, issues.CreateInput{Title: "No cabe"}); !errors.Is(err, issues.ErrDepth) {
		t.Fatalf("noveno nivel: %v", err)
	}
	if res, err := e.svc.List(ctx, e.cp, issues.ParseQuery("")); err != nil || res.Total != issues.MaxDepth {
		t.Fatalf("no se abrió nada: %d (%v)", res.Total, err)
	}
}
