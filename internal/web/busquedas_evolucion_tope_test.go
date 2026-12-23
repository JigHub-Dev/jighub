package web

import (
	"slices"
	"testing"
)

func TestLosProyectosSinCoincidenciasTienenTope(t *testing.T) {
	list := []string{"a/1", "a/2", "a/3"}
	for _, c := range []struct {
		N    int `json:"-"`
		want []string
	}{
		{3, []string{"a/1", "a/2", "a/3"}},
		{2, []string{"a/1", "a/2", "y 1 más"}},
		{1, []string{"a/1", "y 2 más"}},
	} {
		if got := shortNames(list, c.N); !slices.Equal(got, c.want) {
			t.Errorf("shortNames(%d) = %v, se esperaba %v", c.N, got, c.want)
		}
	}
	if !slices.Equal(list, []string{"a/1", "a/2", "a/3"}) {
		t.Errorf("cambió la lista de entrada: %v", list)
	}
}
