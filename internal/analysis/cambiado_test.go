package analysis

import (
	"slices"
	"testing"
)

// De un cambio solo cuentan sus líneas nuevas, y lo que cubre cualquier informe vale por todos.
func TestCoberturaDeLoAnadido(t *testing.T) {
	added := map[string][]int32{"a.go": {3, 8}, "sin-informe.go": {1, 2}}
	files := []File{
		{Path: "a.go", Hit: []int32{1, 4}, Miss: []int32{5, 6, 20, 30}},
		{Path: "a.go", Hit: []int32{6, 6}, Miss: []int32{3, 3}},
		{Path: "otro.go", Hit: []int32{1, 100}},
	}
	if covered, total := AddedTotals(files, added); covered != 3 || total != 4 { // 3, 4 y 6 cubiertas; 5 no; 7 y 8 no se miden
		t.Errorf("%d de %d", covered, total)
	}
	got := OnlyAdded(files[0], added["a.go"])
	if got.Covered != 2 || got.Total != 4 || !slices.Equal(got.Hit, []int32{3, 4}) || !slices.Equal(got.Miss, []int32{5, 6}) {
		t.Errorf("%+v", got)
	}
	if got := Without([]int32{1, 10, 20, 22}, []int32{3, 4, 9, 20}); !slices.Equal(got, []int32{1, 2, 5, 8, 21, 22}) {
		t.Errorf("sin las cubiertas: %v", got)
	}
	if got := OnlyAdded(files[0], nil); got.Total != 0 || len(got.Hit)+len(got.Miss) != 0 {
		t.Errorf("sin líneas nuevas: %+v", got)
	}
}
