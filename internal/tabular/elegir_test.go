package tabular

import (
	"slices"
	"testing"
)

func TestSelect(t *testing.T) {
	tb, err := Parse([]byte("nombre,edad\nÁlvaro,30\nbea,4\n,n/a\nCarlos,\nana,100\n"), ',')
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		filter string
		col    int
		desc   bool
		want   []int
	}{
		{"", 0, false, []int{0, 1, 2, 3, 4}},
		{"", 9, true, []int{0, 1, 2, 3, 4}},
		{"", 1, false, []int{0, 4, 1, 3, 2}},
		{"", 1, true, []int{3, 1, 4, 0, 2}},
		{"ALVA", 0, false, []int{0}},
		{"a", 1, false, []int{0, 4, 1, 3, 2}},
		{"zzz", 1, false, []int{}},
	} {
		if got := tb.Select(c.filter, c.col, c.desc); !slices.Equal(got, c.want) {
			t.Errorf("%q col %d desc %v: %v, quería %v", c.filter, c.col, c.desc, got, c.want)
		}
	}
}

func TestSelectIn(t *testing.T) {
	tb, err := Parse([]byte("a,b\nsol,luna\nluna,sol\nmar\n"), ',')
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[int][]int{0: {0, 1}, 1: {1}, 2: {0}, 9: {0, 1}} {
		if got := tb.SelectIn("luna", in, 0, false); !slices.Equal(got, want) {
			t.Errorf("columna %d: %v, quería %v", in, got, want)
		}
	}
}

func TestSelectNumeric(t *testing.T) {
	tb, err := Parse([]byte("n\n10\n9\n-1\n2%\n\"\"\n100\n30\n40\n50\n60\nx\n"), ',')
	if err != nil {
		t.Fatal(err)
	}
	got := tb.Select("", 1, false)
	want := []int{2, 3, 1, 0, 6, 7, 8, 9, 5, 10}
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Fatalf("%v, quería %v", got, want)
	}
}
