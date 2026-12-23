package debajo

import (
	"reflect"
	"testing"
)

func TestWatchMine(t *testing.T) {
	u := WatchMine(7, []Mine{
		{Path: "a.go", Op: "modify", Diff: "@@ -2,3 +2,3 @@\n x\n-b\n+B\n y\n@@ -20,0 +21,1 @@\n+z\n"},
		{Path: "nuevo.go", OldPath: "viejo.go", Op: "rename"},
		{Path: "c.go", Op: "add", Diff: "@@ -0,0 +1 @@\n+c\n"},
	}, true)
	if want := []string{"a.go", "viejo.go", "nuevo.go", "c.go"}; !reflect.DeepEqual(u.Files, want) {
		t.Errorf("Files = %v", u.Files)
	}
	if want := []Range{{3, 3}, {20, 21}}; !reflect.DeepEqual(u.Ranges["a.go"], want) || len(u.Ranges) != 1 || u.Since != 7 {
		t.Errorf("Ranges = %v", u.Ranges)
	}
	if u := WatchMine(7, []Mine{{Path: "a.go", Op: "modify", Diff: "@@ -1 +1 @@\n-a\n+b\n"}}, false); len(u.Ranges) != 0 {
		t.Errorf("sin líneas: %v", u.Ranges)
	}
}

func TestSummarize(t *testing.T) {
	got := Summarize(Under{Since: 3, Total: 3, Changes: []UnderChange{
		{Tx: 4, Files: []UnderFile{{Path: "a", Lines: LinesSame}, {Path: "b", Lines: LinesNear}}},
		{Tx: 5, Files: []UnderFile{{Path: "a", Lines: LinesApart}}},
		{Tx: 6, Files: []UnderFile{{Path: "a", Lines: LinesNear}}},
	}})
	if want := (Signal{Since: 3, Changes: 3, Lines: 2, Files: []string{"a", "b"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Summarize = %+v", got)
	}
}
