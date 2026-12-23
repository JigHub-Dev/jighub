package web

import (
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"jighub/internal/deps"
)

// Con nombres hostiles el dibujo sigue bien formado y solo tiene las etiquetas y atributos propios: nada que ejecute ni que
// cargue algo de fuera.
func TestDibujoDelMapaConNombresHostiles(t *testing.T) {
	tags := []string{"svg", "g", "title", "path", "rect", "text"}
	attrs := []string{"xmlns", "viewBox", "width", "height", "role", "aria-label", "d", "fill", "stroke", "stroke-opacity",
		"stroke-width", "stroke-dasharray", "fill-opacity", "x", "y", "rx", "font-size"}
	for _, c := range []struct{ title, hostile string }{
		{"cierra la etiqueta", `</title></g></svg><script>alert(1)</script>`},
		{"cierra un atributo", `" onload="alert(1)`},
		{"comillas sueltas", `' onclick='alert(1)`},
		{"objeto de fuera", `<foreignObject><iframe src="https://mal.example">`},
		{"entidad y CDATA", `&lt;x]]><![CDATA[<!DOCTYPE y>`},
		{"instrucción y comentario", `<?xml-stylesheet href="x"?><!--`},
		{"control y dirección", "a\x00b\x1bc\u202ed"},
		{"no es UTF-8", "a\xff\xfeb"},
		{"larguísimo", strings.Repeat("<", 300)},
	} {
		svg := depsMapSVG(deps.Map{Edges: []deps.MapEdge{
			{From: c.hostile, To: "lib", Packages: []deps.MapUse{{Name: c.hostile}}},
			{From: "a", To: "b", Packages: []deps.MapUse{{Name: c.hostile}}},
			{From: "b", To: "a"},
		}})
		dec := xml.NewDecoder(strings.NewReader(svg))
		for {
			tok, err := dec.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: mal formado: %v en %q", c.title, err, svg)
			}
			switch e := tok.(type) {
			case xml.StartElement:
				if !slices.Contains(tags, e.Name.Local) {
					t.Errorf("%s: etiqueta %q", c.title, e.Name.Local)
				}
				for _, a := range e.Attr {
					if !slices.Contains(attrs, a.Name.Local) {
						t.Errorf("%s: atributo %q", c.title, a.Name.Local)
					}
				}
			case xml.Directive, xml.ProcInst, xml.Comment:
				t.Errorf("%s: sobra %T", c.title, e)
			}
		}
	}
}
