package conv_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/conv"
)

const diffDosBloques = "@@ -1,3 +1,4 @@\n a\n-b\n+B\n+B2\n c\n@@ -20,2 +21,2 @@\n x\n-y\n+Y\n"

func TestRangoDelDiff(t *testing.T) {
	lines, err := conv.RangeFromDiff(diffDosBloques, "new", 2, 4, 3)
	if err != nil || len(lines) != 5 {
		t.Fatalf("contexto = %+v %v", lines, err)
	}
	// Delante van las filas que haya (a y la quitada); dentro del rango, solo las de su lado.
	if lines[0].Sel || lines[1].Op != "-" || lines[1].Sel || !lines[2].Sel || lines[4].Text != "c" || !lines[4].Sel {
		t.Fatalf("marcas = %+v", lines)
	}
	a := &conv.CommentAnchor{Side: "new", Start: 2, Line: 4, Ctx: lines}
	if text, ok := conv.SuggestedText(a); !ok || text != "B\nB2\nc" {
		t.Fatalf("texto = %q %v", text, ok)
	}
	for _, c := range []struct {
		name, side  string
		start, line int
		want        error
	}{
		{"salta de bloque", "new", 4, 22, conv.ErrBadRange},
		{"al revés", "new", 4, 2, conv.ErrBadRange},
		{"empieza fuera", "new", 10, 21, conv.ErrBadRange},
		{"acaba fuera", "new", 2, 9, conv.ErrBadAnchor},
		{"demasiado largo", "new", 1, conv.MaxRangeLines + 1, conv.ErrRangeTooLong},
		{"lado raro", "mid", 1, 2, conv.ErrBadAnchor},
	} {
		if _, err := conv.RangeFromDiff(diffDosBloques, c.side, c.start, c.line, 3); !errors.Is(err, c.want) || !errors.Is(err, conv.ErrBadAnchor) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// Del lado viejo: la quitada entra, las añadidas no.
	old, err := conv.RangeFromDiff(diffDosBloques, "old", 1, 3, 3)
	if err != nil || len(old) != 3 || old[1].Text != "b" || !old[0].Sel {
		t.Fatalf("lado viejo = %+v %v", old, err)
	}
	// Una sola línea sigue igual que antes.
	if start, err := conv.RangeStart(7, 7); start != 0 || err != nil {
		t.Errorf("una línea: %d %v", start, err)
	}
}

func TestRelocateSigueElRangoEntero(t *testing.T) {
	lines, err := conv.RangeFromDiff("@@ -0,0 +1,3 @@\n+uno\n+dos\n+tres\n", "new", 2, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	a := &conv.CommentAnchor{Side: "new", Start: 2, Line: 3, Ctx: lines}
	if line, ok := conv.Relocate("@@ -0,0 +1,4 @@\n+cero\n+uno\n+dos\n+tres\n", a); !ok || line != 4 {
		t.Errorf("desplazado: %d %v", line, ok)
	}
	for name, diff := range map[string]string{
		"cambió la primera del rango": "@@ -0,0 +1,3 @@\n+uno\n+otra\n+tres\n",
		"algo en medio":               "@@ -0,0 +1,4 @@\n+uno\n+dos\n+nueva\n+tres\n",
	} {
		if line, ok := conv.Relocate(diff, a); ok {
			t.Errorf("%s: %d", name, line)
		}
	}
}

func TestComentarUnRango(t *testing.T) {
	e := setup(t)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "1"}
	ana := conv.Actor{Kind: "agent", Name: "robot"}
	var diff strings.Builder
	diff.WriteString("@@ -0,0 +1,300 @@\n")
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&diff, "+l%d\n", i)
	}
	lines, err := conv.RangeFromDiff(diff.String(), "new", 10, 14, 3)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(start, line int) error {
		_, err := e.svc.AddComment(t.Context(), sub, ana, conv.CommentInput{Body: "mira", Anchor: &conv.Anchor{Tx: 1, Path: "x.go", Side: "new", Start: start, Line: line, Ctx: lines}})
		return err
	}
	// El tope lo pone el servicio, venga de donde venga.
	if err := ask(1, 201); !errors.Is(err, conv.ErrRangeTooLong) {
		t.Fatalf("tope: %v", err)
	}
	if err := ask(15, 14); !errors.Is(err, conv.ErrBadRange) {
		t.Fatalf("al revés: %v", err)
	}
	if err := ask(10, 14); err != nil {
		t.Fatal(err)
	}
	if err := ask(14, 14); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Load(t.Context(), sub, conv.Viewer{})
	if err != nil || len(got.Lines) != 2 {
		t.Fatalf("%+v %v", got.Lines, err)
	}
	if a := got.Lines[0].Root.Anchor; a.Start != 10 || a.Line != 14 || a.First() != 10 {
		t.Errorf("rango: %+v", a)
	}
	if a := got.Lines[1].Root.Anchor; a.Start != 0 || a.First() != 14 {
		t.Errorf("una línea: %+v", a)
	}
}
