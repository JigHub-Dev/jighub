package web

import (
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

// jig responde `after_green` para todo cuando no conserva corridas (PETICIONES-A-JIG J5): el verde manda.
func TestCoveredByGreen(t *testing.T) {
	st := &vbase.Status{Tip: 50, Green: 48}
	for _, c := range []struct {
		in   jigd.Coverage
		want string
	}{
		{jigd.Coverage{Tx: 48, Position: "after_green"}, "before_green"},
		{jigd.Coverage{Tx: 49, Position: "after_green"}, "after_green"},
		{jigd.Coverage{Tx: 12, Position: "after_green", FailedIn: &jigd.Run{}}, "after_green"},
		{jigd.Coverage{Tx: 12, Position: "reverted"}, "reverted"},
	} {
		if got := coveredByGreen(c.in, st).Position; got != c.want {
			t.Errorf("tx %d %s: %s, quería %s", c.in.Tx, c.in.Position, got, c.want)
		}
	}
}
