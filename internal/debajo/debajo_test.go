package debajo

import (
	"reflect"
	"testing"
)

func TestSplitSpec(t *testing.T) {
	for _, c := range []struct {
		in, path string
		ranges   []Range
		bad      bool
	}{
		{in: "a/b.go", path: "a/b.go"},
		{in: "a/b.go:10-40,55", path: "a/b.go", ranges: []Range{{10, 40}, {55, 55}}},
		{in: "raro:nombre", path: "raro:nombre"},
		{in: "acaba:", path: "acaba:"},
		{in: "a.go:0", bad: true},
		{in: "a.go:9-3", bad: true},
		{in: "a.go:1-2-3", bad: true},
	} {
		path, ranges, err := SplitSpec(c.in)
		if (err != nil) != c.bad || path != c.path || !reflect.DeepEqual(ranges, c.ranges) {
			t.Errorf("SplitSpec(%q) = %q %v %v", c.in, path, ranges, err)
		}
	}
	if got := Format([]Range{{12, 42}, {60, 60}}); got != "12-42,60" {
		t.Errorf("Format = %q", got)
	}
}

func TestEdits(t *testing.T) {
	diff := "@@ -2,4 +2,5 @@ func f()\n a\n-b\n+B\n+B2\n c\n d\n@@ -20,0 +22,2 @@\n+x\n+y\n"
	got, ok := Edits(diff)
	if want := []Edit{{At: 3, Del: 1, Ins: 2}, {At: 21, Del: 0, Ins: 2}}; !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("Edits = %v %v", got, ok)
	}
	for _, bad := range []string{"", "@@ -1,3 +1,3 @@\n a\n-b\n", "@@ -1 +1 @@\n-a\n+b\nbasura\n", "sin tramos"} {
		if got, ok := Edits(bad); ok {
			t.Errorf("Edits(%q) = %v, y está incompleto", bad, got)
		}
	}
}

func TestFollow(t *testing.T) {
	mine := []Range{{10, 20}}
	for _, c := range []struct {
		name  string
		edits []Edit
		level Level
		after []Range
	}{
		{"lejos, delante", []Edit{{At: 1, Del: 1, Ins: 4}}, Apart, []Range{{13, 23}}},
		{"lejos, detrás", []Edit{{At: 40, Del: 2, Ins: 0}}, Apart, []Range{{10, 20}}},
		{"pegada arriba", []Edit{{At: 9, Del: 1, Ins: 2}}, Near, []Range{{11, 21}}},
		{"pegada abajo", []Edit{{At: 21, Del: 0, Ins: 3}}, Near, []Range{{10, 20}}},
		{"insertada delante", []Edit{{At: 10, Del: 0, Ins: 3}}, Near, []Range{{13, 23}}},
		{"insertada dentro", []Edit{{At: 15, Del: 0, Ins: 3}}, Same, []Range{{10, 23}}},
		{"cambia una línea", []Edit{{At: 12, Del: 1, Ins: 1}}, Same, []Range{{10, 20}}},
		{"pisa el principio", []Edit{{At: 8, Del: 4, Ins: 1}}, Same, []Range{{8, 17}}},
		{"borra todo", []Edit{{At: 10, Del: 11, Ins: 0}}, Same, []Range{{10, 9}}},
	} {
		level, after := Follow(mine, c.edits)
		if level != c.level || !reflect.DeepEqual(after, c.after) {
			t.Errorf("%s: %v %v, quería %v %v", c.name, level, after, c.level, c.after)
		}
	}
}
