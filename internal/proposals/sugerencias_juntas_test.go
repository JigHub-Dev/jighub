package proposals

import (
	"context"
	"strings"
	"testing"
)

// Varias sugerencias sobre un archivo: todas se buscan antes de cambiar nada.
func TestReplaceLines(t *testing.T) {
	sg := func(line int, original string, lines ...string) Suggestion {
		return Suggestion{Path: "f", Line: line, Original: original, Lines: lines}
	}
	rango := func(start, line int, original string, lines ...string) Suggestion {
		s := sg(line, original, lines...)
		s.Start = start
		return s
	}
	old := "a\nb\nc\nd\ne\n"
	for name, c := range map[string]struct {
		cur, want string // want vacío: se rechaza
		sgs       []Suggestion
	}{
		"dos, en cualquier orden":      {old, "a\nB\nB2\nc\nD\ne\n", []Suggestion{sg(4, "d", "D"), sg(2, "b", "B", "B2")}},
		"contiguas":                    {old, "a\nC\nd\ne\n", []Suggestion{sg(2, "b"), sg(3, "c", "C")}},
		"borra y cambia":               {old, "a\nc\nD\ne\n", []Suggestion{sg(2, "b"), sg(4, "d", "D")}},
		"movidas":                      {"z\n" + old, "z\nA\nb\nc\nd\nE\n", []Suggestion{sg(1, "a", "A"), sg(5, "e", "E")}},
		"mismas líneas":                {old, "", []Suggestion{sg(2, "b", "B"), rango(2, 3, "b\nc", "x")}},
		"una caducó, no entra ninguna": {"a\nbb\nc\nd\ne\n", "", []Suggestion{sg(4, "d", "D"), sg(2, "b", "B")}},
		"una no cambia nada":           {old, "", []Suggestion{sg(4, "d", "D"), sg(2, "b", "b")}},
	} {
		olds := make([][]byte, len(c.sgs))
		for i := range olds {
			olds[i] = []byte(old)
		}
		got, err := replaceLines(context.Background(), []byte(c.cur), olds, c.sgs)
		if c.want == "" {
			if err == nil || !IsUserError(err) {
				t.Errorf("%s: debía negarse, salió %q %v", name, got, err)
			}
		} else if err != nil || string(got) != c.want {
			t.Errorf("%s: %q %v, quería %q", name, got, err, c.want)
		}
	}
	_, err := replaceLines(context.Background(), []byte(old), [][]byte{[]byte(old), []byte(old)}, []Suggestion{sg(2, "b", "B"), sg(2, "b", "C")})
	if err == nil || !strings.Contains(err.Error(), "mismas líneas") {
		t.Fatalf("dos sobre la misma línea: %v", err)
	}
	if _, _, err := byPath(make([]Suggestion, MaxSuggestions+1)); err == nil || !IsUserError(err) {
		t.Fatalf("tope: %v", err)
	}
}
