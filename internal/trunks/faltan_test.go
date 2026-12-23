package trunks_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestSinLlevar(t *testing.T) {
	of := func(n int64) *int64 { return &n }
	rows := []store.TrunkIndex{ // como los da la base: del más nuevo al más viejo
		{Tx: 12, Kind: "revert", OfTx: of(3)},  // deshace algo de antes de nacer: falta llevarlo
		{Tx: 11, Kind: "revert", OfTx: of(10)}, // se anula con el @10
		{Tx: 10, Kind: "land"},
		{Tx: 9, Kind: "land"}, // llegó a principal desde v1
		{Tx: 8, Kind: "land"}, // llevado
		{Tx: 7, Kind: "land"}, // llevado en el mismo tramo
		{Tx: 6, Kind: "land"}, // falta
	}
	ch := trunks.NewChain([]trunks.Trunk{
		{Name: "principal", Principal: true, GraftsOut: []trunks.Graft{hop("principal", 7, 8, "v1", 1)}},
		version("v1", "principal", 5, hop("v1", 2, 2, "principal", 9), hop("v1", 1, 1, "v2", 1)),
		version("v2", "principal", 5),
	}, nil)
	for name, want := range map[string][]int64{"v1": {12, 6}, "v2": {12, 9, 6}} {
		got, err := ch.Missing(context.Background(), name, rows, 5)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("faltan en %s: %v %v, quería %v", name, got, err, want)
		}
	}
}
