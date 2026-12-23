package geojson

// Un TopoJSON guarda los bordes una sola vez («arcs») y las geometrías los citan por número. Aquí se rearman como GeoJSON y se
// dibujan igual. Citar muchas veces el mismo borde no hace crecer el resultado más allá de MaxVertices.

import (
	"encoding/json"
	"math"
	"slices"
)

type topology struct {
	Transform *struct {
		Scale     []float64 `json:"scale"`
		Translate []float64 `json:"translate"`
	} `json:"transform"`
	Arcs    [][][]float64              `json:"arcs"`
	Objects map[string]json.RawMessage `json:"objects"`
}

type topoGeometry struct {
	Type        string            `json:"type"`
	Arcs        json.RawMessage   `json:"arcs"`
	Coordinates json.RawMessage   `json:"coordinates"`
	Geometries  []json.RawMessage `json:"geometries"`
	Properties  json.RawMessage   `json:"properties"`
	ID          json.RawMessage   `json:"id"`
}

type topoFeature struct {
	Type       string          `json:"type"`
	ID         json.RawMessage `json:"id,omitempty"`
	Properties json.RawMessage `json:"properties,omitempty"`
	Geometry   any             `json:"geometry"`
}

type topoShape struct {
	Type        string `json:"type"`
	Coordinates any    `json:"coordinates"`
}

type rebuilder struct {
	arcs         [][][2]float64
	scale, shift [2]float64
	vertices     int
}

func (b *rebuilder) full() bool { return b.vertices > MaxVertices }

// place pasa una posición cuantizada a grados, con seis decimales (unos 10 cm).
func (b *rebuilder) place(x, y float64) [2]float64 {
	round := func(v float64) float64 {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e9 {
			return 1e9 // fuera de rango: Parse la descarta y lo dice
		}
		return math.Round(v*1e6) / 1e6
	}
	return [2]float64{round(x*b.scale[0] + b.shift[0]), round(y*b.scale[1] + b.shift[1])}
}

// line une los bordes citados; el número negativo ^i es el borde i al revés.
func (b *rebuilder) line(refs []int) [][2]float64 {
	out := [][2]float64{}
	for _, ref := range refs {
		reversed := ref < 0
		if reversed {
			ref = ^ref
		}
		if ref >= len(b.arcs) || b.full() {
			continue
		}
		arc := b.arcs[ref]
		if reversed {
			arc = slices.Clone(arc)
			slices.Reverse(arc)
		}
		if len(out) > 0 && len(arc) > 0 {
			arc = arc[1:] // el primer punto repite el último del borde anterior
		}
		b.vertices += len(arc)
		out = append(out, arc...)
	}
	return out
}

func (b *rebuilder) lines(refs [][]int) [][][2]float64 {
	out := make([][][2]float64, 0, len(refs))
	for _, r := range refs {
		if b.full() {
			break
		}
		out = append(out, b.line(r))
	}
	return out
}

func decode[T any](raw json.RawMessage) (v T) {
	if len(raw) > 0 && json.Unmarshal(raw, &v) != nil {
		var zero T
		return zero
	}
	return v
}

// shape es la geometría GeoJSON de g; nil si no hay nada que dibujar.
func (b *rebuilder) shape(g topoGeometry) any {
	point := func(p []float64) []float64 {
		if len(p) < 2 {
			return nil
		}
		at := b.place(p[0], p[1])
		b.vertices++
		return at[:]
	}
	switch g.Type {
	case "Point":
		return topoShape{g.Type, point(decode[[]float64](g.Coordinates))}
	case "MultiPoint":
		var out [][]float64
		for _, p := range decode[[][]float64](g.Coordinates) {
			if b.full() {
				break
			}
			out = append(out, point(p))
		}
		return topoShape{g.Type, out}
	case "LineString":
		return topoShape{g.Type, b.line(decode[[]int](g.Arcs))}
	case "MultiLineString", "Polygon":
		return topoShape{g.Type, b.lines(decode[[][]int](g.Arcs))}
	case "MultiPolygon":
		var out [][][][2]float64
		for _, p := range decode[[][][]int](g.Arcs) {
			if b.full() {
				break
			}
			out = append(out, b.lines(p))
		}
		return topoShape{g.Type, out}
	}
	return nil
}

func parseTopology(data []byte) (*Map, error) {
	var t topology
	if json.Unmarshal(data, &t) != nil || t.Objects == nil {
		return nil, ErrNotGeoJSON
	}
	b := &rebuilder{scale: [2]float64{1, 1}}
	quantized := t.Transform != nil && len(t.Transform.Scale) >= 2 && len(t.Transform.Translate) >= 2
	if quantized {
		b.scale, b.shift = [2]float64{t.Transform.Scale[0], t.Transform.Scale[1]}, [2]float64{t.Transform.Translate[0], t.Transform.Translate[1]}
	}
	b.arcs = make([][][2]float64, len(t.Arcs))
	for i, arc := range t.Arcs {
		var x, y float64
		for _, p := range arc {
			if len(p) < 2 {
				continue
			}
			if quantized { // cada posición es lo que avanza desde la anterior
				x, y = x+p[0], y+p[1]
			} else {
				x, y = p[0], p[1]
			}
			b.arcs[i] = append(b.arcs[i], b.place(x, y))
		}
	}
	names := make([]string, 0, len(t.Objects))
	for name := range t.Objects {
		names = append(names, name)
	}
	slices.Sort(names)

	features, extra, geometries, deep := []topoFeature{}, 0, 0, false
	for _, name := range names {
		type pending struct {
			raw   json.RawMessage
			depth int
		}
		stack := []pending{{t.Objects[name], 0}}
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			g := decode[topoGeometry](p.raw)
			if g.Type == "GeometryCollection" {
				if p.depth >= MaxDepth {
					deep = true
					continue
				}
				for i := len(g.Geometries) - 1; i >= 0 && geometries < MaxGeometries; i-- {
					geometries++
					stack = append(stack, pending{g.Geometries[i], p.depth + 1})
				}
				continue
			}
			if len(features) > MaxElements || b.full() {
				extra++
				continue
			}
			if shape := b.shape(g); shape != nil {
				features = append(features, topoFeature{Type: "Feature", ID: g.ID, Properties: g.Properties, Geometry: shape})
			}
		}
	}
	out, err := json.Marshal(map[string]any{"type": "FeatureCollection", "features": features})
	if err != nil {
		return nil, ErrSyntax
	}
	m, err := parse(out)
	if err != nil {
		return nil, err
	}
	m.Total, m.Cut, m.Deep = m.Total+extra, m.Cut+extra, m.Deep || deep
	return m, nil
}
