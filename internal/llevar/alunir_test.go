package llevar

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/proposals"
)

func TestLlevarAlUnirLimpiaLaListaDeTroncos(t *testing.T) {
	got := trunkNames([]string{" v1 ", "", "v2", "v1"})
	if want := []string{"v1", "v2"}; !slices.Equal(got, want) {
		t.Fatalf("troncos: %v, quería %v", got, want)
	}
}

func TestLlevarAlUnirDiceDondeChocaSinListarloTodo(t *testing.T) {
	c := &ClashError{Tx: 7, Trunk: "v1"}
	for _, p := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		c.Clashes = append(c.Clashes, proposals.Clash{Path: p})
	}
	got := clashReason(c)
	for _, want := range []string{"a, b, c, d, e, y 2 más", "jig graft principal@7", "No entró nada"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}
