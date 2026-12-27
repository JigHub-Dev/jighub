// Package geojson lee un GeoJSON de cualquiera y lo deja listo para dibujarlo como SVG, sin mapa de fondo ni nada de fuera.
//
// Todo está acotado: elementos, vértices, geometrías, profundidad y propiedades; lo recortado se cuenta para decirlo. No hay
// recursión (las GeometryCollection anidadas van en una pila con tope) ni coste cuadrático.
package geojson

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	MaxBytes      = 4 << 20
	MaxElements   = 2000
	MaxVertices   = 100_000
	MaxGeometries = 20_000
	MaxDepth      = 8 // colecciones de geometrías dentro de colecciones
	MaxProps      = 30
	MaxKeyRunes   = 80
	MaxValueRunes = 300
	MaxPropBytes  = 256 << 10
	maxNameRunes  = 120

	side    = 100_000 // lado mayor del dibujo, en unidades del viewBox
	minSpan = 0.002   // grados: un punto solo se ve en un marco de unos 200 m
	maxLat  = 75      // latitud a partir de la cual no se estrecha más la longitud
)

var (
	ErrNotGeoJSON = idioma.NuevoError(textos.ProyectoBaseAGeoNoEs)
	ErrSyntax     = idioma.NuevoError(textos.ProyectoBaseAGeoJSON)
	ErrTooBig     = idioma.NuevoError(textos.ProyectoBaseAGeoGrande)
)

// Prop es una propiedad de un elemento, siempre como texto.
type Prop struct{ Key, Value string }

// Element es un elemento ya proyectado: un trazo SVG por clase de geometría.
type Element struct {
	Name                 string // vacío si las propiedades y el id no dan uno
	Kind                 string
	Areas, Lines, Points string // atributo d
	Props                []Prop
	MoreProps            int // propiedades que no se muestran
}

// Map es el GeoJSON leído.
type Map struct {
	Elements  []Element
	ViewBox   string
	Total     int // elementos del archivo
	Cut       int // elementos sin dibujar por los topes
	Empty     int // elementos sin ninguna geometría que dibujar
	Discarded int // posiciones que no son números finitos o se salen del rango
	Vertices  int
	Deep      bool // había colecciones más anidadas que MaxDepth
	PropsCut  bool

	West, South, East, North float64
}

type object struct {
	Type        json.RawMessage `json:"type"`
	Features    json.RawMessage `json:"features"`
	Geometry    json.RawMessage `json:"geometry"`
	Geometries  json.RawMessage `json:"geometries"`
	Coordinates json.RawMessage `json:"coordinates"`
	Properties  json.RawMessage `json:"properties"`
	ID          json.RawMessage `json:"id"`
}

type pos struct{ lon, lat float64 }

// shape es lo dibujable de un elemento antes de proyectarlo.
type shape struct {
	points       []pos
	lines, rings [][]pos
	polygons     int
}

type reader struct {
	m          Map
	shapes     []shape
	geometries int
	propBytes  int
	full       bool // se acabaron los vértices o las geometrías
}

// Parse lee un GeoJSON o un TopoJSON. Un elemento que no cabe en los topes se cuenta en Cut; no se dibuja a medias.
func Parse(data []byte) (*Map, error) {
	return ajeno.Analizar(context.Background(), "geojson", len(data), ajeno.Tope, ajeno.Plazo, func() (*Map, error) { return parseHere(data) })
}

func parseHere(data []byte) (*Map, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooBig
	}
	return parse(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
}

func parse(data []byte) (*Map, error) {
	var top object
	if err := json.Unmarshal(data, &top); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) {
			return nil, ErrNotGeoJSON
		}
		return nil, ErrSyntax
	}
	r := &reader{}
	switch text(top.Type) {
	case "Topology":
		return parseTopology(data)
	case "FeatureCollection":
		ok := each(top.Features, func(raw json.RawMessage) bool {
			r.m.Total++
			if r.full || r.m.Total > MaxElements {
				r.m.Cut++
				return true
			}
			var f object
			if json.Unmarshal(raw, &f) != nil {
				r.m.Empty++
				return true
			}
			r.element(f, f.Geometry)
			return true
		})
		if !ok {
			return nil, ErrNotGeoJSON
		}
	case "Feature":
		r.m.Total = 1
		r.element(top, top.Geometry)
	case "Point", "MultiPoint", "LineString", "MultiLineString", "Polygon", "MultiPolygon", "GeometryCollection":
		r.m.Total = 1
		r.element(object{}, data)
	default:
		return nil, ErrNotGeoJSON
	}
	r.project()
	return &r.m, nil
}

// text es la cadena de un valor JSON; vacío si no es una cadena.
func text(raw json.RawMessage) string {
	if len(raw) == 0 || raw[0] != '"' {
		return ""
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// each recorre un arreglo sin cargarlo entero; el elemento que recibe f solo vale durante la llamada. false: no es un arreglo.
func each(raw json.RawMessage, f func(json.RawMessage) bool) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return false
	}
	var item json.RawMessage
	for dec.More() {
		if dec.Decode(&item) != nil {
			return false
		}
		if !f(item) {
			break
		}
	}
	return true
}

func (r *reader) element(f object, geometry json.RawMessage) {
	var sh shape
	before := r.m.Vertices
	type pending struct {
		raw   json.RawMessage
		depth int
	}
	stack := []pending{{geometry, 0}}
	for len(stack) > 0 && !r.full {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var g object
		if len(p.raw) == 0 || json.Unmarshal(p.raw, &g) != nil {
			continue
		}
		switch text(g.Type) {
		case "Point":
			r.coordinates(&sh, g.Coordinates, 1)
		case "MultiPoint":
			r.coordinates(&sh, g.Coordinates, -2)
		case "LineString":
			r.coordinates(&sh, g.Coordinates, 2)
		case "MultiLineString":
			r.coordinates(&sh, g.Coordinates, -3)
		case "Polygon":
			r.coordinates(&sh, g.Coordinates, 3)
		case "MultiPolygon":
			r.coordinates(&sh, g.Coordinates, 4)
		case "GeometryCollection":
			if p.depth >= MaxDepth {
				r.m.Deep = true
				continue
			}
			from := len(stack)
			each(g.Geometries, func(raw json.RawMessage) bool {
				if r.geometries++; r.geometries > MaxGeometries {
					r.full = true
					return false
				}
				stack = append(stack, pending{bytes.Clone(raw), p.depth + 1})
				return true
			})
			slices.Reverse(stack[from:]) // se dibujan en el orden del archivo
		}
	}
	if r.full {
		r.m.Vertices = before
		r.m.Cut++
		return
	}
	if len(sh.points) == 0 && len(sh.lines) == 0 && len(sh.rings) == 0 {
		r.m.Empty++
		return
	}
	el := Element{}
	r.properties(&el, f)
	r.m.Elements = append(r.m.Elements, el)
	r.shapes = append(r.shapes, sh)
}

// coordinates recorre el arreglo de una geometría sin recursión. want es la profundidad de las posiciones (Point 1,
// LineString 2, Polygon 3, MultiPolygon 4); en negativo, lo mismo para MultiPoint (-2) y MultiLineString (-3).
func (r *reader) coordinates(sh *shape, raw json.RawMessage, want int) {
	multiPoint, multiLine := want == -2, want == -3
	if want < 0 {
		want = -want
	}
	isPoint := want == 1 || multiPoint
	isLine := !isPoint && (want == 2 || multiLine)
	isArea := !isPoint && !isLine

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var (
		depth, n int
		lon, lat float64
		bad      bool
		path     []pos
		ringNo   int  // anillo dentro del polígono en curso
		noOuter  bool // el contorno no sirve: sus huecos tampoco
	)
	for {
		t, err := dec.Token()
		if err != nil {
			return
		}
		switch v := t.(type) {
		case json.Delim:
			switch v {
			case '[':
				depth++
				if depth == want {
					n, bad = 0, false
				}
				if isArea && depth == want-2 {
					ringNo, noOuter = 0, false
				}
			case ']':
				switch {
				case depth == want:
					if bad || n < 2 || !(lon >= -180 && lon <= 180 && lat >= -90 && lat <= 90) {
						r.m.Discarded++
						break
					}
					if r.m.Vertices >= MaxVertices {
						r.full = true
						return
					}
					r.m.Vertices++
					if isPoint {
						sh.points = append(sh.points, pos{lon, lat})
					} else {
						path = append(path, pos{lon, lat})
					}
				case depth == want-1 && isLine:
					if len(path) >= 2 {
						sh.lines = append(sh.lines, path)
					}
					path = nil
				case depth == want-1 && isArea:
					ok := len(path) >= 3 && !noOuter
					if ok {
						sh.rings = append(sh.rings, path)
						if ringNo == 0 {
							sh.polygons++
						}
					} else if ringNo == 0 {
						noOuter = true
					}
					ringNo++
					path = nil
				}
				depth--
			default:
				return // un objeto dentro de las coordenadas: no es una geometría
			}
		case json.Number:
			if depth == want {
				if n < 2 {
					f, err := v.Float64()
					if err != nil {
						bad = true
					}
					if n == 0 {
						lon = f
					} else {
						lat = f
					}
				}
				n++
			}
		default:
			if depth == want && n < 2 {
				bad = true
				n++
			}
		}
	}
}

var nameKeys = []string{"name", "nombre", "title", "titulo", "label"}

func (r *reader) properties(el *Element, f object) {
	var props map[string]json.RawMessage
	if len(f.Properties) > 0 && f.Properties[0] == '{' {
		_ = json.Unmarshal(f.Properties, &props)
	}
	for _, k := range nameKeys {
		if s := strings.TrimSpace(text(props[k])); s != "" {
			el.Name = clip(s, maxNameRunes)
			break
		}
	}
	if el.Name == "" && len(f.ID) > 0 {
		if s := text(f.ID); s != "" {
			el.Name = clip(s, maxNameRunes)
		} else if c := f.ID[0]; c == '-' || (c >= '0' && c <= '9') {
			el.Name = clip(string(f.ID), maxNameRunes)
		}
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, k := range keys {
		if i >= MaxProps || r.propBytes >= MaxPropBytes {
			el.MoreProps = len(keys) - i
			if i < MaxProps {
				r.m.PropsCut = true
			}
			return
		}
		p := Prop{Key: clip(k, MaxKeyRunes), Value: value(props[k])}
		r.propBytes += len(p.Key) + len(p.Value)
		el.Props = append(el.Props, p)
	}
}

// value es el texto de una propiedad: las cadenas sin comillas y lo demás como JSON en una línea.
func value(raw json.RawMessage) string {
	if len(raw) > 0 && raw[0] == '"' {
		return clip(text(raw), MaxValueRunes)
	}
	if len(raw) <= 4*MaxValueRunes {
		var b bytes.Buffer
		if json.Compact(&b, raw) == nil {
			return clip(b.String(), MaxValueRunes)
		}
	}
	return clip(string(raw[:min(len(raw), 4*MaxValueRunes+4)]), MaxValueRunes)
}

// clip recorta s a n caracteres, con «…», en una copia que no retiene la cadena entera.
func clip(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return strings.ToValidUTF8(s[:at], "") + "…"
		}
		i++
	}
	return strings.Clone(s)
}

// project pasa lo leído a trazos: cilíndrica equidistante, con la longitud estrechada por el coseno de la latitud central.
func (r *reader) project() {
	m := &r.m
	r.unwrap()
	w, s, e, n := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	see := func(ps []pos) {
		for _, p := range ps {
			w, e = min(w, p.lon), max(e, p.lon)
			s, n = min(s, p.lat), max(n, p.lat)
		}
	}
	for i := range r.shapes {
		sh := &r.shapes[i]
		see(sh.points)
		for _, l := range sh.lines {
			see(l)
		}
		for _, l := range sh.rings {
			see(l)
		}
	}
	if len(r.shapes) == 0 {
		return
	}
	m.West, m.South, m.East, m.North = w, s, e, n
	if m.West > 180 {
		m.West -= 360
	}
	if m.East > 180 {
		m.East -= 360
	}
	k := math.Cos(min(max((s+n)/2, -maxLat), maxLat) * math.Pi / 180)
	wide, high := (e-w)*k, n-s
	span := max(wide, high, minSpan)
	pad := span * 0.05
	// lo que sea muy estrecho o muy bajo se centra en un marco que no baje de una décima del lado mayor
	least := max(span*0.1, minSpan)
	boxW, boxH := max(wide, least)+2*pad, max(high, least)+2*pad
	left, top := (boxW-wide)/2, (boxH-high)/2
	scale := side / max(boxW, boxH)
	m.ViewBox = "0 0 " + strconv.Itoa(int(math.Round(boxW*scale))) + " " + strconv.Itoa(int(math.Round(boxH*scale)))

	var b []byte
	move := func(cmd byte, p pos) {
		if cmd != 0 {
			b = append(b, cmd)
		} else {
			b = append(b, ' ')
		}
		b = strconv.AppendInt(b, int64(math.Round(((p.lon-w)*k+left)*scale)), 10)
		b = append(b, ' ')
		b = strconv.AppendInt(b, int64(math.Round((n-p.lat+top)*scale)), 10)
	}
	paths := func(ps [][]pos, closed bool) string {
		b = b[:0]
		for _, l := range ps {
			for i, p := range l {
				switch i {
				case 0:
					move('M', p)
				case 1:
					move('L', p)
				default:
					move(0, p)
				}
			}
			if closed {
				b = append(b, 'Z')
			}
		}
		return string(b)
	}
	for i := range r.shapes {
		sh, el := &r.shapes[i], &m.Elements[i]
		el.Areas = paths(sh.rings, true)
		el.Lines = paths(sh.lines, false)
		b = b[:0]
		for _, p := range sh.points {
			move('M', p)
			b = append(b, 'h', '0') // un punto es un trazo de largo cero con extremos redondos: no crece al acercar
		}
		el.Points = string(b)
		el.Kind = kind(len(sh.points), len(sh.lines), sh.polygons)
	}
}

func kind(points, lines, polygons int) string {
	switch {
	case points > 0 && lines == 0 && polygons == 0:
		return pick(points, textos.ProyectoBaseAGeoPunto, textos.ProyectoBaseAGeoPuntos)
	case lines > 0 && points == 0 && polygons == 0:
		return pick(lines, textos.ProyectoBaseAGeoLinea, textos.ProyectoBaseAGeoLineas)
	case polygons > 0 && points == 0 && lines == 0:
		return pick(polygons, textos.ProyectoBaseAGeoPoligono, textos.ProyectoBaseAGeoPoligonos)
	}
	return textos.ProyectoBaseAGeoVarias.En(idioma.ES)
}

// pick es la forma que toca a n, en español: Element.Kind se guarda así y KindIn lo traduce al pintar.
func pick(n int, one, many idioma.Texto) string {
	if n == 1 {
		return one.En(idioma.ES)
	}
	return many.En(idioma.ES)
}

// KindIn es la clase de un elemento (Element.Kind) en el idioma de ctx.
func KindIn(ctx context.Context, kind string) string {
	for _, t := range []idioma.Texto{textos.ProyectoBaseAGeoPunto, textos.ProyectoBaseAGeoPuntos, textos.ProyectoBaseAGeoLinea,
		textos.ProyectoBaseAGeoLineas, textos.ProyectoBaseAGeoPoligono, textos.ProyectoBaseAGeoPoligonos, textos.ProyectoBaseAGeoVarias} {
		if kind == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return kind
}
