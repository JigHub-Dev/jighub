package stl

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

const ascii = `solid cubo
 facet normal 0 0 1
  outer loop
   vertex 0 0 1
   vertex 2 0 1
   vertex 0 3 1
  endloop
 endfacet
 facet normal 0 0 -1
  outer loop
   vertex 0 0 0
   vertex 2 0 0
   vertex 0 3 0
  endloop
 endfacet
endsolid cubo
`

func TestASCII(t *testing.T) {
	m, err := Parse([]byte(ascii))
	if err != nil {
		t.Fatal(err)
	}
	if m.Triangles != 2 || m.Size != [3]float64{2, 3, 1} {
		t.Fatalf("pieza: %d %v", m.Triangles, m.Size)
	}
	d := m.Draw("arriba")
	if len(d.Paths) != 1 || strings.Count(d.Paths[0].D, "Z") != 2 || !strings.HasPrefix(d.ViewBox, "0 0 ") {
		t.Errorf("desde arriba: %+v", d)
	}
	for _, v := range Views {
		if len(m.Draw(v).Paths) == 0 {
			t.Errorf("%s: sin trazos", v)
		}
	}
}

func TestBinarioYBasura(t *testing.T) {
	data := make([]byte, 84+50*2)
	copy(data, "solid que miente")
	binary.LittleEndian.PutUint32(data[80:], 2)
	for i, x := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		binary.LittleEndian.PutUint32(data[96+4*i:], math.Float32bits(x))
	}
	binary.LittleEndian.PutUint32(data[146:], math.Float32bits(float32(math.NaN())))
	m, err := Parse(data)
	if err != nil || m.Triangles != 1 || m.Discarded != 1 {
		t.Fatalf("binario: %v %+v", err, m)
	}
	for _, bad := range []string{"", "hola", "solid x\nvertex 1 2", strings.Repeat("a", 200)} {
		if _, err := Parse([]byte(bad)); err != ErrNotSTL {
			t.Errorf("%.20q: %v", bad, err)
		}
	}
	big := make([]byte, 84+50*(MaxTriangles+1))
	binary.LittleEndian.PutUint32(big[80:], MaxTriangles+1)
	if _, err := Parse(big); err != ErrTooBig {
		t.Errorf("demasiados triángulos: %v", err)
	}
}
