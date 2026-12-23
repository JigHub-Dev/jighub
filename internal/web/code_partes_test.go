package web

import (
	"bytes"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadPartRepartsWholeLines(t *testing.T) {
	// líneas de largos distintos, una de ellas más larga que dos partes
	src := "a\nbb\n" + strings.Repeat("x", 45) + "\nccc\n\ndddd\neeeee\nfin"
	const size = 8
	var joined []byte
	lines := 0
	for part := 1; part <= (len(src)+size-1)/size; part++ {
		data, first, cut, err := readPart(iotest.OneByteReader(strings.NewReader(src)), part, size)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) == 0 {
			continue
		}
		if first != lines {
			t.Errorf("parte %d: empieza tras %d líneas, quería %d", part, first, lines)
		}
		if cut {
			if len(data) != 2*size {
				t.Errorf("parte %d: corte de %d bytes", part, len(data))
			}
			data = []byte(src[:strings.Index(src, "ccc")]) // lo que habría entero
		}
		joined = append(joined, data...)
		lines += bytes.Count(data, []byte("\n"))
	}
	if string(joined) != src {
		t.Errorf("las partes no suman el archivo:\n%q\n%q", joined, src)
	}
	for line, want := range map[int]int{1: 1, 2: 1, 3: 1, 4: 7, 8: 9, 999: 9} {
		got, err := partOfLine(strings.NewReader(src), line, size)
		if err != nil || got != want {
			t.Errorf("línea %d en la parte %d, quería %d (%v)", line, got, want, err)
		}
	}
}
