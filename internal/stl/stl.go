// Package stl lee una pieza STL (binaria o de texto) de cualquiera y la proyecta a trazos SVG planos, sin JavaScript ni nada de
// fuera. Todo está acotado: bytes, triángulos y tamaño de las coordenadas; lo que no es un número se descarta.
package stl

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"math"
	"slices"
	"strconv"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	MaxBytes     = 4 << 20
	MaxTriangles = 30_000
	Shades       = 6

	maxCoord = 1e9
	side     = 10_000 // lado mayor del dibujo, en unidades del viewBox
)

var (
	ErrNotSTL = idioma.NuevoError(textos.ProyectoBaseBNoSTL)
	ErrTooBig = idioma.NuevoError(textos.ProyectoBaseBPiezaGrande)
)

type vec [3]float64

// Mesh son los triángulos leídos y lo que mide la pieza.
type Mesh struct {
	tris      [][3]vec
	Triangles int
	Discarded int
	Size      [3]float64 // ancho, fondo y alto, en las unidades del archivo
}

// Path es un trazo de un mismo tono; van del fondo hacia delante.
type Path struct {
	Shade int // 0 (en sombra) a Shades-1 (de frente a la luz)
	D     string
}

// Drawing es la pieza vista desde un lado.
type Drawing struct {
	ViewBox string
	Paths   []Path
}

// Parse lee data.
func Parse(data []byte) (*Mesh, error) {
	return ajeno.Analizar(context.Background(), "stl", len(data), ajeno.Tope, ajeno.Plazo, func() (*Mesh, error) { return parseHere(data) })
}

func parseHere(data []byte) (*Mesh, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooBig
	}
	m := &Mesh{}
	var err error
	if n := binaryCount(data); n >= 0 {
		if n > MaxTriangles {
			return nil, ErrTooBig
		}
		for i := range n {
			at := 84 + 50*i + 12 // tras la normal, que se calcula de los vértices
			var t [3]vec
			for v := range 3 {
				for c := range 3 {
					t[v][c] = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[at+12*v+4*c:])))
				}
			}
			m.add(t)
		}
	} else {
		err = m.ascii(data)
	}
	if err != nil {
		return nil, err
	}
	if len(m.tris) == 0 {
		return nil, ErrNotSTL
	}
	lo, hi := m.tris[0][0], m.tris[0][0]
	for _, t := range m.tris {
		for _, v := range t {
			for c := range 3 {
				lo[c], hi[c] = min(lo[c], v[c]), max(hi[c], v[c])
			}
		}
	}
	m.Triangles = len(m.tris)
	m.Size = [3]float64{hi[0] - lo[0], hi[1] - lo[1], hi[2] - lo[2]}
	return m, nil
}

// binaryCount es el número de triángulos de un STL binario, o -1 si no lo es. Uno de texto empieza por «solid»; hay binarios
// que también, y se reconocen porque el tamaño cuadra justo con la cuenta.
func binaryCount(data []byte) int {
	if len(data) < 84 {
		return -1
	}
	n := int64(binary.LittleEndian.Uint32(data[80:]))
	want := 84 + 50*n
	switch {
	case want == int64(len(data)):
		return int(n)
	case bytes.HasPrefix(bytes.TrimLeft(data[:80], " \t\r\n"), []byte("solid")):
		return -1
	case n > 0 && want < int64(len(data)):
		return int(n)
	}
	return -1
}

func (m *Mesh) add(t [3]vec) {
	for _, v := range t {
		for _, x := range v {
			if !(x >= -maxCoord && x <= maxCoord) { // también NaN
				m.Discarded++
				return
			}
		}
	}
	m.tris = append(m.tris, t)
}

func (m *Mesh) ascii(data []byte) error {
	if !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n\ufeff"), []byte("solid")) {
		return ErrNotSTL
	}
	words := bufio.NewScanner(bytes.NewReader(data))
	words.Split(bufio.ScanWords)
	var t [3]vec
	n := 0
	for words.Scan() {
		if words.Text() != "vertex" {
			continue
		}
		for c := range 3 {
			if !words.Scan() {
				return ErrNotSTL
			}
			x, err := strconv.ParseFloat(words.Text(), 64)
			if err != nil {
				x = math.NaN()
			}
			t[n][c] = x
		}
		if n++; n == 3 {
			n = 0
			if len(m.tris) >= MaxTriangles {
				return ErrTooBig
			}
			m.add(t)
		}
	}
	if words.Err() != nil {
		return ErrNotSTL
	}
	return nil
}

func dot(a, b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func cross(a, b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func unit(a vec) vec {
	l := math.Sqrt(dot(a, a))
	if l == 0 || math.IsInf(l, 0) {
		return vec{}
	}
	return vec{a[0] / l, a[1] / l, a[2] / l}
}

// Views son los lados desde los que se puede mirar; el primero es el de entrada. El eje Z es la altura.
var Views = []string{"isometrica", "frente", "lado", "arriba"}

// basis son los ejes de la pantalla (derecha y arriba) y el que viene hacia quien mira.
func basis(view string) (right, up, toward vec) {
	switch view {
	case "frente":
		return vec{1, 0, 0}, vec{0, 0, 1}, vec{0, -1, 0}
	case "lado":
		return vec{0, 1, 0}, vec{0, 0, 1}, vec{1, 0, 0}
	case "arriba":
		return vec{1, 0, 0}, vec{0, 1, 0}, vec{0, 0, 1}
	}
	toward = unit(vec{1, -1, 1})
	right = unit(vec{1, 1, 0})
	return right, cross(toward, right), toward
}

// Draw proyecta la pieza sin perspectiva: primero lo de más lejos, para que lo de delante lo tape.
func (m *Mesh) Draw(view string) (out Drawing) {
	defer ajeno.Red("stl.dibujo", func(error) { out = Drawing{} })
	return m.drawHere(view)
}

func (m *Mesh) drawHere(view string) Drawing {
	right, up, toward := basis(view)
	light := unit(vec{toward[0] + up[0]/2 - right[0]/3, toward[1] + up[1]/2 - right[1]/3, toward[2] + up[2]/2 - right[2]/3})

	type face struct {
		x, y  [3]float64
		depth float64
		shade int
	}
	faces := make([]face, 0, len(m.tris))
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, t := range m.tris {
		var f face
		for i, v := range t {
			f.x[i], f.y[i] = dot(v, right), -dot(v, up)
			f.depth += dot(v, toward)
			minX, maxX = min(minX, f.x[i]), max(maxX, f.x[i])
			minY, maxY = min(minY, f.y[i]), max(maxY, f.y[i])
		}
		a := vec{t[1][0] - t[0][0], t[1][1] - t[0][1], t[1][2] - t[0][2]}
		b := vec{t[2][0] - t[0][0], t[2][1] - t[0][1], t[2][2] - t[0][2]}
		lit := math.Abs(dot(unit(cross(a, b)), light))
		f.shade = max(0, min(int(lit*Shades), Shades-1))
		faces = append(faces, f)
	}
	span := max(maxX-minX, maxY-minY)
	if !(span > 0) {
		span = 1
	}
	pad := span * 0.04
	minX, minY, maxX, maxY = minX-pad, minY-pad, maxX+pad, maxY+pad
	scale := side / max(maxX-minX, maxY-minY)
	slices.SortStableFunc(faces, func(a, b face) int { return cmp.Compare(a.depth, b.depth) })

	out := Drawing{ViewBox: "0 0 " + strconv.Itoa(int(math.Ceil((maxX-minX)*scale))) + " " + strconv.Itoa(int(math.Ceil((maxY-minY)*scale)))}
	var d []byte
	shade := -1
	flush := func() {
		if len(d) > 0 {
			out.Paths = append(out.Paths, Path{Shade: shade, D: string(d)})
			d = d[:0]
		}
	}
	for _, f := range faces {
		var x, y [3]int64
		for i := range 3 {
			x[i], y[i] = int64(math.Round((f.x[i]-minX)*scale)), int64(math.Round((f.y[i]-minY)*scale))
		}
		// Todos con el mismo sentido: con el relleno «nonzero», dos opuestos en un mismo trazo se restarían.
		if (x[1]-x[0])*(y[2]-y[0])-(x[2]-x[0])*(y[1]-y[0]) < 0 {
			x[1], x[2], y[1], y[2] = x[2], x[1], y[2], y[1]
		}
		if f.shade != shade {
			flush()
			shade = f.shade
		}
		for i := range 3 {
			c := byte('L')
			if i == 0 {
				c = 'M'
			}
			d = append(d, c)
			d = strconv.AppendInt(d, x[i], 10)
			d = append(d, ' ')
			d = strconv.AppendInt(d, y[i], 10)
		}
		d = append(d, 'Z')
	}
	flush()
	return out
}
