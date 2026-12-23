package geojson

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"type":"FeatureCollection","features":[{"type":"Feature","id":1,"properties":{"name":"a"},"geometry":{"type":"GeometryCollection","geometries":[{"type":"MultiPolygon","coordinates":[[[[0,0],[1,0],[1,1],[0,0]]]]},{"type":"Point","coordinates":[1e999,0]}]}}]}`))
	f.Add([]byte(`{"type":"Topology","transform":{"scale":[1e308,1e308],"translate":[0,0]},"arcs":[[[1,1],[1,1]]],"objects":{"a":{"type":"MultiPolygon","arcs":[[[0,-1,9,-9223372036854775808]]]}}}`))
	f.Add([]byte(`{"type":"Polygon","coordinates":` + strings.Repeat("[", 100)))
	f.Add([]byte(`{"type":"MultiLineString","coordinates":[1,[2,[3,{}]]]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := Parse(data)
		if err != nil {
			return
		}
		if len(m.Elements) > MaxElements || m.Vertices > MaxVertices {
			t.Fatalf("%d elementos y %d vértices", len(m.Elements), m.Vertices)
		}
	})
}
