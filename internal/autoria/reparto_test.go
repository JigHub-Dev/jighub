package autoria

import (
	"slices"
	"testing"
)

func TestRepartoDeLineas(t *testing.T) {
	got := LineShares(map[string]int{"bot": 3, "ana": 3, "luis": 9, "": 4})
	want := []LineShare{{"luis", 9}, {"ana", 3}, {"bot", 3}}
	if !slices.Equal(got, want) {
		t.Errorf("reparto: %v", got)
	}
}
