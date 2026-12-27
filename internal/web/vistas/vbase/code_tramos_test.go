package vbase

import "testing"

// En un archivo largo cada trozo sale una sola vez: pintado en la página o en un tramo; en uno corto no hay tramos.
func TestTramosRepartenTodosLosTrozos(t *testing.T) {
	for chunks := range 40 {
		vm := FileVM{Chunks: chunks, Llanas: []string{}}
		var seen []int
		for c := range vm.Pintados() {
			seen = append(seen, c)
		}
		for k := 1; k <= vm.Tramos(); k++ {
			a, b := vm.TramoTrozos(k)
			if a >= b {
				t.Fatalf("%d trozos: el tramo %d está vacío", chunks, k)
			}
			for c := a; c < b; c++ {
				seen = append(seen, c)
			}
		}
		if len(seen) != chunks {
			t.Fatalf("%d trozos: salen %v", chunks, seen)
		}
		for i, c := range seen {
			if i != c {
				t.Fatalf("%d trozos: salen %v", chunks, seen)
			}
		}
		vm.Llanas = nil
		if vm.Pintados() != chunks || vm.Tramos() > 0 {
			t.Fatalf("%d trozos sin partir: %d pintados y %d tramos", chunks, vm.Pintados(), vm.Tramos())
		}
	}
}
