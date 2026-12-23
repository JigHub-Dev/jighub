package stl

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte("solid a\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 NaN\nendloop\nendfacet\nendsolid\n"))
	f.Add([]byte(strings.Repeat("\x00", 80) + "\x01\x00\x00\x00" + strings.Repeat("\xff", 50)))
	f.Add([]byte("solid\nvertex 1e-320 0 0 vertex 0 0 0 vertex 0 0 0"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := Parse(data)
		if err != nil {
			return
		}
		if m.Triangles > MaxTriangles {
			t.Fatalf("%d triángulos", m.Triangles)
		}
		for _, view := range Views {
			m.Draw(view)
		}
	})
}
