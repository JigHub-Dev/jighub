package geojson

import (
	"errors"
	"strings"
	"testing"
)

func mustParse(t *testing.T, s string) *Map {
	t.Helper()
	m, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestParseCollection(t *testing.T) {
	m := mustParse(t, `{"type":"FeatureCollection","features":[
	 {"type":"Feature","properties":{"nombre":"Plaza","url":"javascript:alert(1)","n":3,"o":{ "a" : [1, 2] }},"geometry":{"type":"Point","coordinates":[-74,4,2600]}},
	 {"type":"Feature","id":7,"properties":null,"geometry":{"type":"MultiLineString","coordinates":[[[-74,4],[-73,5]],[[-74,5],[-73,4]]]}},
	 {"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[-74,4],[-73,4],[-73,5],[-74,4]],[[-73.8,4.2],[-73.2,4.2],[-73.2,4.8],[-73.8,4.2]]]}},
	 {"type":"Feature","geometry":{"type":"MultiPolygon","coordinates":[[[[-74,4],[-73,4],[-73,5]]],[[[-72,4],[-71,4],[-71,5]]]]}},
	 {"type":"Feature","geometry":{"type":"GeometryCollection","geometries":[{"type":"MultiPoint","coordinates":[[-74,4],[-73,5]]},{"type":"LineString","coordinates":[[-74,4],[-73,5]]}]}},
	 {"type":"Feature","geometry":null}
	]}`)
	if m.Total != 6 || len(m.Elements) != 5 || m.Empty != 1 || m.Cut != 0 || m.Discarded != 0 {
		t.Fatalf("cuentas: %+v", m)
	}
	kinds := []string{"Punto", "Líneas", "Polígono", "Polígonos", "Varias geometrías"}
	for i, e := range m.Elements {
		if e.Kind != kinds[i] {
			t.Errorf("elemento %d: %q, quería %q", i, e.Kind, kinds[i])
		}
	}
	p := m.Elements[0]
	if p.Name != "Plaza" || !strings.HasSuffix(p.Points, "h0") || len(p.Props) != 4 {
		t.Fatalf("punto: %+v", p)
	}
	if p.Props[2].Key != "o" || p.Props[2].Value != `{"a":[1,2]}` {
		t.Errorf("objeto como texto: %+v", p.Props[2])
	}
	if m.Elements[1].Name != "7" || strings.Count(m.Elements[1].Lines, "M") != 2 {
		t.Errorf("líneas: %+v", m.Elements[1])
	}
	if strings.Count(m.Elements[2].Areas, "Z") != 2 {
		t.Errorf("el hueco es un segundo anillo: %q", m.Elements[2].Areas)
	}
	if m.West != -74 || m.East != -71 || m.South != 4 || m.North != 5 || !strings.HasPrefix(m.ViewBox, "0 0 100000 ") {
		t.Errorf("marco: %v %v %v %v %q", m.West, m.South, m.East, m.North, m.ViewBox)
	}
}

func TestParseBareGeometryAndSinglePoint(t *testing.T) {
	m := mustParse(t, "\xef\xbb\xbf"+`{"type":"Point","coordinates":[10,20]}`)
	if len(m.Elements) != 1 || m.ViewBox != "0 0 100000 100000" || m.Elements[0].Points != "M50000 50000h0" {
		t.Fatalf("%q %+v", m.ViewBox, m.Elements)
	}
}

func TestParseDiscardsBadPositions(t *testing.T) {
	m := mustParse(t, `{"type":"FeatureCollection","features":[
	 {"type":"Feature","geometry":{"type":"MultiPoint","coordinates":[[1e999,0],[500,0],[0,91],["1",2],[1],[null,null],[1,2]]}},
	 {"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0]],[[0,0],[1,0],[1,1]]]}},
	 {"type":"Feature","geometry":{"type":"LineString","coordinates":[[500000,900000],[500100,900100]]}},
	 {"type":"Feature","geometry":{"type":"LineString","coordinates":{"x":1}}},
	 7
	]}`)
	if len(m.Elements) != 1 || m.Discarded != 8 || m.Empty != 4 || m.Vertices != 6 {
		t.Fatalf("elementos %d, descartadas %d, vacíos %d, vértices %d", len(m.Elements), m.Discarded, m.Empty, m.Vertices)
	}
}

func TestParseRejects(t *testing.T) {
	for in, want := range map[string]error{
		`[1,2]`:                         ErrNotGeoJSON,
		`{"type":"Topology"}`:           ErrNotGeoJSON,
		`{"a":1}`:                       ErrNotGeoJSON,
		`{"type":"FeatureCollection"}`:  ErrNotGeoJSON,
		`{`:                             ErrSyntax,
		strings.Repeat("[", 100_000):    ErrSyntax,
		strings.Repeat(" ", MaxBytes+1): ErrTooBig,
	} {
		if _, err := Parse([]byte(in)); !errors.Is(err, want) {
			t.Errorf("%.40q: %v, quería %v", in, err, want)
		}
	}
}

func TestParseCaps(t *testing.T) {
	point := `{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]}}`
	m := mustParse(t, `{"type":"FeatureCollection","features":[`+strings.Repeat(point+",", MaxElements+4)+point+`]}`)
	if len(m.Elements) != MaxElements || m.Cut != 5 || m.Total != MaxElements+5 {
		t.Fatalf("elementos: %d, recortados %d de %d", len(m.Elements), m.Cut, m.Total)
	}
	line := `{"type":"Feature","geometry":{"type":"LineString","coordinates":[` + strings.Repeat("[1,2],", MaxVertices) + `[1,2]]}}`
	m = mustParse(t, `{"type":"FeatureCollection","features":[`+point+`,`+line+`,`+point+`]}`)
	if len(m.Elements) != 1 || m.Cut != 2 || m.Vertices != 1 {
		t.Fatalf("vértices: %d elementos, %d recortados, %d vértices", len(m.Elements), m.Cut, m.Vertices)
	}
}

func TestParseDeepCollections(t *testing.T) {
	g := `{"type":"Point","coordinates":[1,2]}`
	for range 40 {
		g = `{"type":"GeometryCollection","geometries":[` + g + `]}`
	}
	m := mustParse(t, g)
	if !m.Deep || len(m.Elements) != 0 {
		t.Fatalf("debía cortar en la profundidad %d: %+v", MaxDepth, m)
	}
}

func TestParsePropertiesCaps(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{"largo":"` + strings.Repeat("ñ", 1000) + `"`)
	for i := range 40 {
		b.WriteString(`,"k` + strings.Repeat("x", i) + `":1`)
	}
	b.WriteString(`}}`)
	m := mustParse(t, b.String())
	e := m.Elements[0]
	if len(e.Props) != MaxProps || e.MoreProps != 11 {
		t.Fatalf("propiedades: %d y %d más", len(e.Props), e.MoreProps)
	}
	for _, p := range e.Props {
		if n := len([]rune(p.Value)); n > MaxValueRunes+1 {
			t.Errorf("%q: %d caracteres", p.Key, n)
		}
	}
}
