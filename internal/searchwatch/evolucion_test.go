package searchwatch

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/codesearch"
)

func TestLaMuestraHaciaAtrasEsAcotada(t *testing.T) {
	for _, c := range []struct {
		since, tip uint64
		want       []int64
	}{
		{0, 0, nil},
		{0, 1, nil},
		{50, 50, nil},
		{60, 50, nil},
		{0, 3, []int64{2, 1}},
		{0, 1000, []int64{975, 950, 925, 900, 875, 850, 825, 800}},
	} {
		if got := spread(c.since, c.tip); !slices.Equal(got, c.want) {
			t.Errorf("spread(%d, %d) = %v, se esperaba %v", c.since, c.tip, got, c.want)
		}
	}
}

func TestElRecuentoDeUnPase(t *testing.T) {
	file := func(n int) codesearch.FileResult { return codesearch.FileResult{Found: &codesearch.Found{Matches: n}} }
	c := countOf(codesearch.Watched{Files: []codesearch.FileResult{file(2), file(1), {}}})
	if c.Lines != 3 || c.Files != 2 || c.Partial {
		t.Errorf("%+v", c)
	}
	if !countOf(codesearch.Watched{Unindexed: 1}).Partial || !countOf(codesearch.Watched{Cut: true}).Partial {
		t.Error("con el tope o sin índice es «al menos»")
	}
}

func TestLaMetaYElCSV(t *testing.T) {
	zero := 0
	e := Evolution{Goal: &zero}
	if e.Met() {
		t.Error("sin nada mirado no está cumplida")
	}
	e.Series = []Series{{Project: "acme/web", Points: []Count{{Tx: 3, Lines: 4, Files: 2}, {Tx: 9}}}}
	if !e.Met() || !strings.Contains(e.Summary(), "cumplida") {
		t.Errorf("con 0 está cumplida: %q", e.Summary())
	}
	e.Series[0].Points[1].Partial = true
	if e.Met() {
		t.Error("con una cifra parcial no se puede decir")
	}
	var b strings.Builder
	if err := e.CSV(&b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"proyecto,cambio,anotado,lineas,archivos,parcial\n", "acme/web,3,", ",4,2,false\n", "acme/web,9,"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("CSV sin %q: %q", want, b.String())
		}
	}
}
