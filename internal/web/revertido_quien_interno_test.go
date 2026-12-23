package web

import (
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Solo se dice que el servidor revirtió cuando consta que fue el verificador, nunca por el nombre del autor: firmar como «jigd»
// puede cualquiera.
func TestSoloSeDiceQueRevirtioElServidorSiFueElVerificador(t *testing.T) {
	of := uint64(2)
	reversion := func(tx uint64, agent string) jigd.Record {
		return jigd.Record{Tx: tx, Agent: agent, Kind: jigd.Kind{Type: "revert", Of: &of}}
	}
	original := jigd.Record{Tx: 2, Agent: "ana", Kind: jigd.Kind{Type: "land"}}
	con := func(porElVerificador bool) vbase.Status {
		return vbase.Status{Reverts: map[uint64]uint64{2: 6}, ByVerifier: map[uint64]bool{6: porElVerificador}}
	}
	for _, c := range []struct {
		caso, quiero string
		st           vbase.Status
		r            jigd.Record
	}{
		{"la reversión del verificador", "El servidor revirtió ese cambio al buscar al culpable.", con(true), reversion(6, "jigd")},
		{"la reversión a mano", "", con(false), reversion(6, "dev")},
		{"a mano firmada como jigd", "", con(false), reversion(6, "jigd")},
		{"a mano de un cambio que el verificador ya había revertido", "", con(true), reversion(9, "jigd")},
		{"el cambio que revirtió el verificador", "Las pruebas fallaron y el servidor lo revirtió.", con(true), original},
		{"el cambio revertido a mano, o sin saber por quién", "Se deshizo con @6.", con(false), original},
	} {
		if got := c.st.StateOf(c.r).Detail; got != c.quiero {
			t.Errorf("%s: %q", c.caso, got)
		}
	}
	for quiero, st := range map[string]vbase.Status{"Las pruebas fallaron y el servidor lo revirtió.": con(true), "Se deshizo en el tronco.": con(false)} {
		if _, _, got := vcodigo.PositionTxt(jigd.Coverage{Tx: 2, Position: "reverted"}, &st); got != quiero {
			t.Errorf("pestaña Pruebas: %q, se esperaba %q", got, quiero)
		}
	}
}
