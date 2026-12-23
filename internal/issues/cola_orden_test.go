package issues

import (
	"slices"
	"testing"
)

// Delante van los nombrados en su orden, detrás los que ya tenían puesto; lo de otra prioridad no entra y lo sin puesto se
// queda sin él.
func TestRankedFirst(t *testing.T) {
	current := []int{1, 2, 3, 4, 5}
	got := rankedFirst([]int{4, 9, 2}, current, map[int]bool{1: true, 2: true})
	if want := []int{4, 2, 1}; !slices.Equal(got, want) {
		t.Fatalf("%v, quería %v", got, want)
	}
}
