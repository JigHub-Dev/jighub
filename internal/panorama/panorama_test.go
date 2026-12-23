package panorama

import (
	"slices"
	"testing"
)

func TestSortPoneArribaLoQuePideAtencion(t *testing.T) {
	ps := []Project{
		{Slug: "quieto", Trunk: Green},
		{Slug: "trabajando", Trunk: Green, Agents: 2},
		{Slug: "sin-datos", Trunk: Unknown},
		{Slug: "pausado", Trunk: Green, Paused: true},
		{Slug: "atascado", Trunk: Green, SaysStuck: 1},
		{Slug: "pregunta", Trunk: Green, Questions: 1},
		{Slug: "rojo-con-dueno", Trunk: Red, Owner: "ana"},
		{Slug: "rojo", Trunk: Red},
	}
	Sort(ps)
	var got []string
	for _, p := range ps {
		got = append(got, p.Slug)
	}
	want := []string{"rojo", "rojo-con-dueno", "pregunta", "atascado", "pausado", "sin-datos", "trabajando", "quieto"}
	if !slices.Equal(got, want) {
		t.Fatalf("orden %v", got)
	}
	if n := (Report{Projects: ps}).Attention(); n != 5 {
		t.Errorf("piden atención %d", n)
	}
}
