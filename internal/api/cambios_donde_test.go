package api

import (
	"context"
	"testing"

	"jighub/internal/trunks"
)

func TestTroncosDeUnCambio(t *testing.T) {
	in := []trunks.Graft{{FromTrunk: "principal", FromTx: 7, FromTo: 8, ToTrunk: "v1", ToTx: 2}}
	ts := []trunks.Trunk{
		{Name: "principal", Principal: true, GraftsOut: in},
		{Name: "v1", State: "open", OriginTrunk: "principal", OriginTx: 4},
		{Name: "v2", State: "open", OriginTrunk: "principal", OriginTx: 9},
		{Name: "v0", State: "open", OriginTrunk: "principal", OriginTx: 2},
		{Name: "vieja", State: "closed", OriginTrunk: "principal", OriginTx: 1},
		{Name: "propuesta/3", State: "open", OriginTrunk: "principal", OriginTx: 9},
	}
	where, err := trunks.NewChain(ts, nil).Where(context.Background(), 8)
	if err != nil {
		t.Fatal(err)
	}
	got := shippedTrunks(ts, where)
	want := []shippedTrunkJSON{{Trunk: "v1", Has: true, As: 2}, {Trunk: "v2", Has: true, BornFrom: 9}, {Trunk: "v0"}}
	if len(got) != len(want) {
		t.Fatalf("troncos: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, quería %+v", i, got[i], want[i])
		}
	}
}
