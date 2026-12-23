package issues

import (
	"slices"
	"testing"
)

func steps(m DepMap) [][]int {
	var out [][]int
	for _, s := range m.Steps {
		var ns []int
		for _, n := range s {
			ns = append(ns, n.Number)
		}
		out = append(out, ns)
	}
	return out
}

func TestDepMapByStepsAndMilestone(t *testing.T) {
	e := func(blocker, blocked int, in ...int) mapEdge {
		return mapEdge{blocker: MapRef{Number: blocker}, blocked: MapRef{Number: blocked}, blockerIn: slices.Contains(in, blocker), blockedIn: slices.Contains(in, blocked)}
	}
	// 1→2→3→4 y 5→3; 6→7 aparte.
	all := func(in ...int) []mapEdge {
		return []mapEdge{e(1, 2, in...), e(2, 3, in...), e(5, 3, in...), e(3, 4, in...), e(6, 7, in...)}
	}
	got := steps(buildMap(all(), false))
	want := [][]int{{1, 5, 6}, {2, 7}, {3}, {4}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("proyecto: %v", got)
	}
	// El hito solo tiene la #2: entran la #1 (antes) y la #3 (la espera) con lo que la #3 espera además; la #4 y la 6→7 no.
	m := buildMap(all(2), true)
	if got := steps(m); !slices.EqualFunc(got, [][]int{{1, 5}, {2}, {3}}, slices.Equal) {
		t.Fatalf("hito: %v", got)
	}
	for _, n := range m.Nodes() {
		if n.In != (n.Number == 2) {
			t.Fatalf("en el hito: %+v", n)
		}
		if n.Number == 3 && !slices.Equal(n.WaitsFor, []MapRef{{Number: 2}, {Number: 5}}) {
			t.Fatalf("espera: %+v", n)
		}
	}
}

// Un ciclo (uno creado por quien no leía uno de los proyectos) no cuelga el mapa: sus issues van al final. El mismo número en dos
// proyectos son dos nodos, y una dependencia repetida se anota una vez.
func TestDepMapCrossProjectCycle(t *testing.T) {
	mine, theirs := MapRef{Number: 1}, MapRef{Project: "otro", Number: 1}
	loop := []mapEdge{{blocker: mine, blocked: theirs}, {blocker: theirs, blocked: mine}, {blocker: theirs, blocked: mine}}
	for _, scoped := range []bool{false, true} {
		for k := range loop {
			loop[k].blockerIn, loop[k].blockedIn = scoped, scoped
		}
		m := buildMap(loop, scoped)
		if len(m.Steps) != 1 || len(m.Nodes()) != 2 {
			t.Fatalf("ciclo (hito %v): %+v", scoped, m)
		}
		if n := m.Nodes()[0]; n.MapRef != mine || !slices.Equal(n.WaitsFor, []MapRef{theirs}) || n.WaitsFor[0].String() != "otro#1" {
			t.Fatalf("nodos: %+v", m.Nodes())
		}
	}
}
