package histtexto

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

const block = "if u == nil {\n\treturn errSinSesion\n}"

// Un bloque se cuenta en las dos versiones: meterle una línea en medio lo quita aunque el diff no lo enseñe entero.
func TestWalkFindsABlock(t *testing.T) {
	whole := "func f() {\n" + block + "\n}\n"
	broken := "func f() {\nif u == nil {\n\tlog()\n\treturn errSinSesion\n}\n}\n"
	f := fake{txs: []uint64{3, 2, 1}, diffs: map[uint64][]jigd.FileDiff{
		3: {diff("a.go", "modify", "@@ -1,4 +1,5 @@\n func f() {\n if u == nil {\n+\tlog()\n \treturn errSinSesion\n }\n")},
		// @2 toca el archivo lejos del bloque: la cuenta no cambia.
		2: {diff("a.go", "modify", "@@ -5 +5 @@\n-x\n+}\n")},
		1: {diff("a.go", "add", "@@ -0,0 +1,5 @@\n+func f() {\n+if u == nil {\n+\treturn errSinSesion\n+}\n+}\n")},
	}, files: map[string]string{"1 a.go": whole, "2 a.go": whole, "3 a.go": broken}}
	res, err := Walk(context.Background(), f, "p", Query{Text: block + "\r\n", Tx: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 || res.Hits[0].Record.Tx != 3 || res.Hits[0].Kind() != Removed || res.Hits[1].Kind() != Added {
		t.Fatalf("%+v", res.Hits)
	}
	lines := res.Hits[1].Files[0].Lines
	if len(lines) != 3 || lines[0].New != 2 || lines[1].Match() != "\treturn errSinSesion" {
		t.Fatalf("%+v", lines)
	}
}

func TestCheckBlock(t *testing.T) {
	for _, good := range []string{block, "una sola con salto final\n"} {
		if Check(good) != nil {
			t.Errorf("%q se busca", good)
		}
	}
	for _, bad := range []string{"a\nb", "{\n}"} {
		if Check(bad) == nil {
			t.Errorf("%q no se busca", bad)
		}
	}
	if _, err := Regex(context.Background(), "a.c\nd"); err != ErrRegexLines {
		t.Errorf("regex de varias líneas: %v", err)
	}
}
