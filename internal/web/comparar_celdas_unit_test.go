package web

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// El diff dice de cuáles archivos hay comparación por celdas.
func TestDiffDiceQueHayCeldas(t *testing.T) {
	var b bytes.Buffer
	if err := diffJSON(&b, jigd.Diff{Files: []jigd.FileDiff{{Path: "a/T.CSV"}, {Path: "t.tsv"}, {Path: "n.ipynb"}, {Path: "a.go"}}}); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); strings.Count(got, `"cells":"tabla"`) != 2 || strings.Count(got, `"cells":"cuaderno"`) != 1 {
		t.Errorf("cells: %s", got)
	}
}

// En una propuesta la imagen viaja como data: solo si por su contenido es una que se pueda pintar.
func TestImagenEnLinea(t *testing.T) {
	if got := inlineImage(context.Background(), "a.png", []byte("hola")); got == nil || got.Src != "" || got.Note == "" {
		t.Errorf("lo que no es imagen no se manda: %+v", got)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 12"></svg>`)
	if got := inlineImage(context.Background(), "a.svg", svg); got == nil || !strings.HasPrefix(got.Src, "data:image/svg+xml;base64,") || got.Width != 24 {
		t.Errorf("svg: %+v", got)
	}
	if inlineImage(context.Background(), "a.png", nil) != nil {
		t.Error("lo que no existe no tiene lado")
	}
}
