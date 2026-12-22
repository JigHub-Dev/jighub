package conv_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
)

func TestDescripcionSobreTextoViejo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "1"}
	ana := conv.User(e.ana.ID, "ana")
	if err := e.svc.SetDescription(conv.WithBase(ctx, 0), sub, ana, "Uno"); err != nil {
		t.Fatal(err)
	}
	seen, err := e.svc.Load(ctx, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	rev := seen.Description.Rev
	if err := e.svc.SetDescription(conv.WithBase(ctx, rev), sub, ana, "Dos"); err != nil {
		t.Fatal(err)
	}
	for _, old := range []int{0, rev} {
		if err := e.svc.SetDescription(conv.WithBase(ctx, old), sub, ana, "Tres"); !errors.Is(err, conv.ErrStale) {
			t.Fatalf("base %d: %v", old, err)
		}
	}
	got, _ := e.svc.Load(ctx, sub, conv.Viewer{})
	if got.Description.Raw != "Dos" {
		t.Fatalf("se pisó: %q", got.Description.Raw)
	}
	if err := e.svc.SetDescription(conv.WithSeenText(ctx, "Uno"), sub, ana, "Tres"); !errors.Is(err, conv.ErrStale) {
		t.Fatalf("texto visto viejo: %v", err)
	}
	if err := e.svc.SetDescription(conv.WithSeenText(ctx, "Dos"), sub, ana, "Tres"); err != nil {
		t.Fatalf("texto visto de ahora: %v", err)
	}
}
