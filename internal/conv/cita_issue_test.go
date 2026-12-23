package conv

import (
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestAnchorLink(t *testing.T) {
	path, side, tx, start, line := "dir/a (b).go", "new", int64(7), int32(3), int32(5)
	c := store.ConvComment{SubjectKind: "land", AnchorPath: &path, AnchorSide: &side, AnchorTx: &tx, AnchorStart: &start, AnchorLine: &line}
	got := anchorLink(c, "/o/p")
	if !strings.Contains(got, "(/o/p/archivo/@7/dir/a%20%28b%29.go#L3-L5)") || !strings.Contains(got, "líneas 3-5 en @7") {
		t.Errorf("%q", got)
	}
	old := "old"
	c.AnchorSide = &old
	if got := anchorLink(c, "/o/p"); got != "" {
		t.Errorf("el lado de antes no se enlaza: %q", got)
	}
	table := "d.csv"
	c.AnchorSide, c.AnchorPath = &side, &table
	if got := anchorLink(c, "/o/p"); got != "" {
		t.Errorf("una fila no es una línea: %q", got)
	}
	if got := anchorLink(store.ConvComment{SubjectKind: "issue"}, "/o/p"); got != "" {
		t.Errorf("%q", got)
	}
}
