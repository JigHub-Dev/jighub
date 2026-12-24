package api_test

import (
	"context"
	"testing"

	"jighub/internal/community"
)

// Enviar dos veces el formulario de sanción deja una sola; otra nota es otra sanción.
func TestSancionDobleEnvio(t *testing.T) {
	f := withAccounts(t)
	ctx := context.Background()
	com := community.New(f.pool, f.q)
	in := community.SanctionInput{ProjectID: f.pub.ID, By: f.ana, Target: f.beto, Level: community.StepLimit, Duration: community.LimitDurations[0].Key, Note: "igual"}
	first, err := com.Sanction(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := com.Sanction(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Errorf("el segundo envío puso otra sanción: %s y %s", first.ID, second.ID)
	}
	in.Note = "otra"
	other, err := com.Sanction(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == first.ID {
		t.Error("una sanción con otra nota no se guardó")
	}
}
