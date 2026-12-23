package releases

import (
	"slices"
	"testing"
)

func TestNextNumbers(t *testing.T) {
	for _, c := range []struct {
		name         string
		last         []uint64
		width, level int
		onTrunk      bool
		want         []uint64
		pos          int
	}{
		{"parche", []uint64{1, 2, 3}, 3, bumpPatch, false, []uint64{1, 2, 4}, 2},
		{"menor", []uint64{1, 2, 3}, 3, bumpMinor, false, []uint64{1, 3, 0}, 1},
		{"mayor", []uint64{1, 2, 3}, 3, bumpMajor, false, []uint64{2, 0, 0}, 0},
		{"mayor en 0.x", []uint64{0, 4, 1}, 3, bumpMajor, false, []uint64{0, 5, 0}, 1},
		{"dos números, parche", []uint64{1, 4}, 2, bumpPatch, false, []uint64{1, 5}, 1},
		{"dos números, mayor", []uint64{1, 4}, 2, bumpMajor, false, []uint64{2, 0}, 0},
		{"un número", []uint64{7}, 1, bumpPatch, false, []uint64{8}, 0},
		{"parche de v1 en su tronco", []uint64{1}, 1, bumpPatch, true, []uint64{1, 0, 1}, 2},
		{"el proyecto usa tres", []uint64{1, 4}, 3, bumpMinor, false, []uint64{1, 5, 0}, 1},
	} {
		got, pos := nextNumbers(c.last, c.width, c.level, c.onTrunk)
		if !slices.Equal(got, c.want) || pos != c.pos {
			t.Errorf("%s: %v (posición %d), se esperaba %v (%d)", c.name, got, pos, c.want, c.pos)
		}
	}
}

func TestBumpLabels(t *testing.T) {
	got := bumpLabels(NoteRules{Sections: []NoteSection{
		{Title: "Novedades", Labels: []string{"Pantalla"}},
		{Title: "Rompe compatibilidad", Labels: []string{"api"}},
		{Title: "Errores corregidos en funciones", Labels: []string{"bug"}},
	}})
	for name, want := range map[string]int{"pantalla": bumpMinor, "api": bumpMajor, "bug": bumpPatch, "mejora": bumpMinor, "breaking": bumpMajor, "otra": bumpPatch} {
		if got[name] != want {
			t.Errorf("%s: %d, se esperaba %d", name, got[name], want)
		}
	}
}

func TestSplitTagYCalendario(t *testing.T) {
	got, ok := splitTag("release-v1.02-rc1")
	if !ok || got.head != "release-v" || got.digits != "1.02" || got.suffix != "-rc1" {
		t.Fatalf("partida: %+v %v", got, ok)
	}
	for tag, want := range map[string]bool{"v2026.12": true, "2026.12.3": true, "v1.2.0": false, "v2026": false, "26.04": true, "24.10": false} {
		last, ok := splitTag(tag)
		if !ok || isCalendar(last, []tagParts{last}) != want {
			t.Errorf("%s: se esperaba calendario=%v", tag, want)
		}
	}
}
