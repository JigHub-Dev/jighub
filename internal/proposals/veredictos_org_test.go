package proposals_test

import (
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/proposals"
)

// La organización solo endurece: sube lo que se quede corto y no baja nada.
func TestElSueloDeLaOrganizacionSoloEndurece(t *testing.T) {
	floor := accounts.ReviewFloor{MinApprovals: 2, DismissOnPush: true}
	for _, x := range []struct {
		in   proposals.ReviewSettings
		want int
	}{
		{proposals.ReviewSettings{MinApprovals: 1}, 2},
		{proposals.ReviewSettings{MinApprovals: 5}, 2}, // sin exigirlo, su número no contaba
		{proposals.ReviewSettings{Required: true, MinApprovals: 4}, 4},
	} {
		got := x.in.Under(floor)
		if !got.Required || got.MinApprovals != x.want || !got.DismissOnPush {
			t.Errorf("%+v: %+v", x.in, got)
		}
	}
	in := proposals.ReviewSettings{Required: true, DismissOnPush: true, MinApprovals: 3}
	if got := in.Under(accounts.ReviewFloor{}); got != in {
		t.Errorf("sin suelo: %+v", got)
	}
}
