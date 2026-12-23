package web

import (
	"jighub/internal/web/vistas/vbase"
	"testing"
)

// Un "\r" suelto parte la línea en la vista pero no en jig: las dos mitades son del mismo cambio.
func TestRealignBlameConCRSueltos(t *testing.T) {
	got := realignBlame([]vbase.BlameLine{{Tx: 1, Agent: "ana"}, {Tx: 2, Agent: "luis"}}, []byte("a\rb\nc\n"))
	if len(got) != 3 || got[0].Tx != 1 || got[1].Tx != 1 || got[1].Agent != "ana" || got[2].Tx != 2 {
		t.Errorf("%+v", got)
	}
}
