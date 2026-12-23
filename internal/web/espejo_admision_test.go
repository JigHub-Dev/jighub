package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/onboarding"
)

// Con los espejos apagados, el panel de uno que ya existía no ofrece traer ni reanudar.
func TestPanelDeEspejoDondeNoFunciona(t *testing.T) {
	for _, vm := range []MirrorVM{{Soon: true}, {Soon: true, Paused: true}} {
		var out strings.Builder
		vm.Enabled, vm.PauseNote = true, onboarding.MirrorNotHere
		if err := mirrorPanel(vm).Render(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		for _, no := range []string{"/ajustes/espejo/traer", "/ajustes/espejo/reanudar"} {
			if strings.Contains(out.String(), no) {
				t.Errorf("pausado %v: ofrece %s", vm.Paused, no)
			}
		}
	}
}
