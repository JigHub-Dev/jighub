package web

import (
	"context"
	"testing"
	"time"

	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Lo que le salió a medias a quien gastó su rato de pintor no lo recibe quien esperaba la misma carga, ni se guarda.
func TestMemoPintadoSoloSuyo(t *testing.T) {
	c := newCache(10)
	spent := func() bool { return true }
	inside, release := make(chan struct{}), make(chan struct{})
	get := func(own func() bool, out chan string, load func() (readmeOut, error)) {
		v, err := remember(c, "k", forever, false, own, load)
		if err != nil {
			t.Error(err)
		}
		out <- v.HTML
	}
	first, second := make(chan string, 1), make(chan string, 1)
	go get(spent, first, func() (readmeOut, error) {
		close(inside)
		<-release
		return readmeOut{HTML: "sin pintar", Partial: true}, nil
	})
	<-inside
	go get(nil, second, func() (readmeOut, error) { return readmeOut{HTML: "pintado"}, nil })
	time.Sleep(50 * time.Millisecond) // que se apunte a la carga en curso
	close(release)
	if a, b := <-first, <-second; a != "sin pintar" || b != "pintado" {
		t.Fatalf("%q %q", a, b)
	}
	if v, ok := peek[readmeOut](c, "k"); !ok || v.HTML != "pintado" {
		t.Fatalf("guardado: %v %+v", ok, v)
	}
}

// Un cuaderno sin hueco no se guarda, y el que se quedó sin tiempo (la espera también lo gasta), solo un momento.
func TestMemoCuadernoAMedias(t *testing.T) {
	defer func(d time.Duration) { vcodigo.MaxNotebookHighlight = d }(vcodigo.MaxNotebookHighlight)
	vcodigo.MaxNotebookHighlight = 0
	nb := &notebook.Notebook{Cells: []notebook.Cell{{Type: "markdown", Source: "# a"}}}
	cut := vcodigo.BuildNotebook(context.Background(), nb, md.Options{})
	if !cut.Cut || cut.Lasts() != vbase.CutKept || cut.Cells[0].Type != "raw" {
		t.Fatalf("sin tiempo: %+v", cut)
	}
	c := newCache(10)
	for key, v := range map[string]*vbase.NBVM{"cortado": cut, "sin hueco": {Busy: true}} {
		if _, err := memo(c, key, forever, func() (*vbase.NBVM, error) { return v, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if e, ok := c.m["cortado"]; !ok || e.exp.After(time.Now().Add(vbase.CutKept)) {
		t.Fatalf("cortado: %v %v", ok, e.exp)
	}
	if _, ok := c.m["sin hueco"]; ok {
		t.Fatal("se guardó lo que salió sin hueco")
	}
}
