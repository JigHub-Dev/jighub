package visitas_test

import (
	"testing"

	"jighub/internal/visitas"
)

func TestByNumber(t *testing.T) {
	got := visitas.ByNumber([]visitas.Pending{{Kind: "issue", Number: 4, New: 2}, {Kind: "discussion", Number: 4, New: 9}}, "issue")
	if len(got) != 1 || got[4] != 2 {
		t.Fatalf("solo las de su tipo: %v", got)
	}
}
