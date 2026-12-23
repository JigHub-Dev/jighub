package mcpsrv

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestDiffPorTrozos(t *testing.T) {
	const lines = 2000
	diff := "@@ -0,0 +1," + strconv.Itoa(lines) + " @@\n"
	for i := 1; i <= lines; i++ {
		diff += "+linea " + strconv.Itoa(i) + "\n"
	}
	from, seen := 1, 0
	for pages := 0; from > 0; pages++ {
		if pages > 10 {
			t.Fatal("no acaba")
		}
		tx := &text{ctx: context.Background()}
		tx.diffPage([]diffPart{{"Diff de x:", diff}}, from)
		out := tx.finish()
		if len([]rune(out)) > diffLimit+600 {
			t.Errorf("un trozo lleva %d caracteres", len([]rune(out)))
		}
		seen += strings.Count(out, "+linea ")
		from = 0
		if _, rest, more := strings.Cut(out, "diff_from="); more {
			n, _, _ := strings.Cut(rest, ")")
			from, _ = strconv.Atoi(n)
		}
	}
	if seen != lines {
		t.Errorf("entre todos los trozos hay %d líneas de %d", seen, lines)
	}
}
