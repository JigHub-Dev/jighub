package issues_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// El encargo de un sub-issue dice de qué es parte y en qué quedó lo que esperaba.
func TestContextText(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	e.queued(t, 3)
	if err := e.svc.SetParent(ctx, e.cp, 3, ana, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, 3, ana, 2); err != nil {
		t.Fatal(err)
	}
	text, err := e.svc.ContextText(ctx, e.cp, "acme-app", 3)
	if err != nil || !strings.Contains(text, "Es parte de #1") || strings.Contains(text, "Dependía") {
		t.Fatalf("con la dependencia abierta: %q %v", text, err)
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.NotPlanned, 0); err != nil {
		t.Fatal(err)
	}
	text, err = e.svc.ContextText(ctx, e.cp, "acme-app", 3)
	if err != nil || !strings.Contains(text, "Dependía de #2") || !strings.Contains(text, "sin hacerse") {
		t.Fatalf("cerrada sin hacerse: %q %v", text, err)
	}
	if text, err := e.svc.ContextText(ctx, e.cp, "acme-app", 1); err != nil || text != "" {
		t.Fatalf("sin nada que contar: %q %v", text, err)
	}
}
