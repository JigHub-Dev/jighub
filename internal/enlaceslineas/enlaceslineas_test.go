package enlaceslineas

import (
	"context"
	"strings"
	"testing"
)

func TestLocateSigueLasLineas(t *testing.T) {
	old := strings.Split("package a\n\nfunc A() {\n\tx()\n}\n\nfunc B() {}", "\n")
	now := strings.Split("package a\n\nimport \"f\"\n\nfunc A() {\n\tx()\n}\n\nfunc C() {}", "\n")
	talks := []Talk{
		{Tx: 1, From: 3, To: 5},  // bajó dos líneas
		{Tx: 1, From: 7, To: 7},  // ya no está
		{Tx: 2, From: 1, To: 99}, // la versión que se mira: tal cual, recortada
		{Tx: 0, From: 3, To: 3},
		{Tx: 9, From: 1, To: 1}, // no se puede leer
	}
	reads := 0
	Locate(context.Background(), talks, 2, now, func(_ context.Context, tx uint64, _ string) ([]string, bool) {
		reads++
		return old, tx == 1
	})
	want := [][2]int{{5, 7}, {0, 0}, {1, 9}, {3, 3}, {0, 0}}
	for i, w := range want {
		if talks[i].NowFrom != w[0] || talks[i].NowTo != w[1] {
			t.Errorf("%d: %d-%d, quería %v", i, talks[i].NowFrom, talks[i].NowTo, w)
		}
	}
	if !talks[1].Gone || talks[4].Gone {
		t.Errorf("ya no está: %v; no se sabe: %v", talks[1].Gone, talks[4].Gone)
	}
	if reads != 2 {
		t.Errorf("cada versión se lee una vez: %d", reads)
	}
	near := Near(talks, 6, 6)
	if len(near) != 2 || near[0].NowFrom != 1 || near[1].NowFrom != 5 {
		t.Errorf("las que tocan la línea 6: %+v", near)
	}
	if all := Near(talks, 0, 0); len(all) != 5 || all[4].NowFrom != 0 {
		t.Errorf("todas, lo perdido al final: %+v", all)
	}
}

func TestNeedles(t *testing.T) {
	got := needles("Dir/a (b).go")
	want := [3]string{"/dir/a (b).go#l", "/dir/a%20%28b%29.go#l", "/dir/a%20(b).go#l"}
	if got != want {
		t.Errorf("%q, quería %q", got, want)
	}
}

func TestPrimeraLineaYCeldas(t *testing.T) {
	if got := firstLine("\n  Esto falla  \nmás abajo"); got != "Esto falla" {
		t.Errorf("%q", got)
	}
	if got := firstLine(strings.Repeat("á", 200)); len([]rune(got)) != 101 {
		t.Errorf("largo: %d", len([]rune(got)))
	}
	if !cellAnchors("a/b.ipynb") || !cellAnchors("x.CSV") || cellAnchors("a.go") || cellAnchors("Makefile") {
		t.Error("qué se comenta por celda")
	}
}

func TestLocateConElNombreDeAntes(t *testing.T) {
	now := []string{"a", "b", "c"}
	talks := []Talk{
		{Path: "viejo.go", Tx: 1, From: 1, To: 2},
		{Path: "viejo.go", Tx: 0, From: 1, To: 1},
		{Path: "viejo.go", Tx: 2, From: 1, To: 2},
	}
	Locate(context.Background(), talks, 5, now, func(_ context.Context, tx uint64, path string) ([]string, bool) {
		if path != "viejo.go" {
			t.Errorf("nombre: %q", path)
		}
		if tx == 1 {
			return []string{"b", "c"}, true
		}
		return []string{"otra", "cosa"}, true
	})
	got := Near(talks, 0, 0)
	if len(got) != 1 || got[0].NowFrom != 2 || got[0].NowTo != 3 {
		t.Errorf("solo lo que sigue en el archivo: %+v", got)
	}
}
