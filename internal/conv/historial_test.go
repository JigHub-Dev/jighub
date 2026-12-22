package conv_test

import (
	"context"
	"strconv"
	"testing"

	"jighub/internal/conv"
)

// Ataque: editar en bucle una descripción para que cada vuelta guarde la anterior. El historial deja de crecer y conserva el
// texto original y la primera edición de cada quien.
func TestAttackDescriptionEditLoopKeepsBoundedHistory(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "1"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	if err := e.svc.SetDescription(ctx, sub, ana, "original"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetDescription(ctx, sub, beto, "de beto"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetDescription(ctx, sub, beto, "otra de beto"); err != nil {
		t.Fatal(err)
	}
	for i := range conv.MaxHistory + 10 {
		if err := e.svc.SetDescription(ctx, sub, ana, strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.Load(ctx, sub, conv.Viewer{})
	if err != nil || got.Description.HTML == "" {
		t.Fatalf("sin descripción: %v", err)
	}
	hist, err := e.svc.History(ctx, got.Description.ID, e.proj, conv.Viewer{HasRole: true})
	if err != nil {
		t.Fatal(err)
	}
	// Las recientes de ana y su primera, más las dos de beto: las ediciones de ana no echan las suyas.
	if len(hist) != conv.MaxHistory+3 {
		t.Fatalf("versiones guardadas: %d", len(hist))
	}
	if hist[0].Raw != "original" || hist[0].By != "beto" || hist[1].Raw != "de beto" {
		t.Fatalf("se perdió el original: %+v", hist[0])
	}
}
