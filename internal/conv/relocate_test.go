package conv_test

import (
	"testing"

	"jighub/internal/conv"
)

func TestRelocateSigueLaLineaEntreVersiones(t *testing.T) {
	lines, err := conv.RangeFromDiff("@@ -0,0 +1,3 @@\n+uno\n+dos\n+tres\n", "new", 0, 3, 3)
	if err != nil {
		t.Fatal("sin contexto", err)
	}
	a := &conv.CommentAnchor{Side: "new", Line: 3, Ctx: lines}
	for _, c := range []struct {
		name, diff string
		line       int
		ok         bool
	}{
		{"igual", "@@ -0,0 +1,3 @@\n+uno\n+dos\n+tres\n", 3, true},
		{"desplazada", "@@ -0,0 +1,4 @@\n+cero\n+uno\n+dos\n+tres\n", 4, true},
		{"cambiada", "@@ -0,0 +1,3 @@\n+uno\n+dos\n+otra\n", 0, false},
		{"repetida y movida", "@@ -0,0 +1,7 @@\n+x\n+uno\n+dos\n+tres\n+uno\n+dos\n+tres\n", 0, false},
	} {
		line, ok := conv.Relocate(c.diff, a)
		if ok != c.ok || ok && line != c.line {
			t.Errorf("%s: %d %v", c.name, line, ok)
		}
	}
}
