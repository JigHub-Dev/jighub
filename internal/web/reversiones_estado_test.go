package web

import (
	"testing"

	"jighub/internal/deployments"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Un @N cuya reversión se revirtió no se rotula «revertido», aunque jig siga dando `reverted_by`.
func TestEstadoConLaReversionRevertida(t *testing.T) {
	of1, of2, two := int64(1), int64(2), uint64(2)
	st := vbase.Status{Tip: 3, Green: 3, Reverts: map[uint64]uint64{1: 2}}
	st.Apply(deployments.Effective([]store.RevertsFromRow{{Tx: 3, OfTx: &of2}, {Tx: 2, OfTx: &of1}}))
	if got := st.StateOf(jigd.Record{Tx: 1, RevertedBy: &two}); got.Kind != "probado" {
		t.Fatalf("@1 volvió: %+v", got)
	}
	cov := coveredByGreen(jigd.Coverage{Tx: 1, Position: "reverted", RevertedBy: &two}, &st)
	if cov.RevertedBy != nil || cov.Position != "before_green" {
		t.Fatalf("la cobertura de @1: %+v", cov)
	}
}
