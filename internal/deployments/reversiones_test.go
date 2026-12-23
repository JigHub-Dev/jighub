package deployments

import (
	"testing"

	"jighub/internal/store"
)

func TestReversionesEfectivas(t *testing.T) {
	rev := func(tx, of int64) store.RevertsFromRow { return store.RevertsFromRow{Tx: tx, OfTx: &of} }
	for _, c := range []struct {
		name    string
		reverts []store.RevertsFromRow // la más nueva primero
		said    uint64
		want    uint64
	}{
		{"revertido", []store.RevertsFromRow{rev(2, 1)}, 2, 2},
		{"la reversión se revirtió", []store.RevertsFromRow{rev(3, 2), rev(2, 1)}, 2, 0},
		{"cadena de tres", []store.RevertsFromRow{rev(4, 3), rev(3, 2), rev(2, 1)}, 2, 2},
		{"cadena de cuatro", []store.RevertsFromRow{rev(5, 4), rev(4, 3), rev(3, 2), rev(2, 1)}, 2, 0},
		{"revertido otra vez después de volver", []store.RevertsFromRow{rev(5, 1), rev(3, 2), rev(2, 1)}, 2, 5},
		{"el índice todavía no la tiene", nil, 2, 2},
		{"en pie", nil, 0, 0},
	} {
		if got := Current(c.reverts, 1, c.said); got != c.want {
			t.Errorf("%s: @1 revertido por @%d, se esperaba @%d", c.name, got, c.want)
		}
	}
	_, restored := Effective([]store.RevertsFromRow{rev(3, 2), rev(2, 1)})
	if !restored[1] || restored[2] {
		t.Errorf("restored: %v", restored)
	}
}
