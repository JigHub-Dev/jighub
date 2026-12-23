package geojson

import (
	"strings"
	"testing"
)

func TestTopoJSON(t *testing.T) {
	// Dos cuadrados vecinos que comparten un borde; cuantizado, con deltas.
	src := `{"type":"Topology","transform":{"scale":[1,1],"translate":[10,40]},
	"arcs":[[[1,0],[0,1]],[[1,1],[-1,0],[0,-1],[1,0]],[[1,0],[1,0],[0,1],[-1,0]]],
	"objects":{"zonas":{"type":"GeometryCollection","geometries":[
		{"type":"Polygon","arcs":[[0,1]],"properties":{"name":"oeste"}},
		{"type":"Polygon","arcs":[[-1,2]],"properties":{"name":"este"}},
		{"type":"Point","coordinates":[1,1]}]}}}`
	m, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Elements) != 3 || m.Total != 3 || m.Elements[0].Name != "oeste" || m.Elements[1].Name != "este" {
		t.Fatalf("elementos: %+v", m)
	}
	if m.West != 10 || m.East != 12 || m.South != 40 || m.North != 41 || m.Discarded != 0 {
		t.Errorf("caja: %v %v %v %v (%d descartadas)", m.West, m.East, m.South, m.North, m.Discarded)
	}
	// Citar un borde muchas veces no multiplica sin fin.
	arc := "[" + strings.Repeat("[0,0],", 999) + "[1,1]]"
	refs := strings.Repeat("0,", 5000) + "0"
	m, err = Parse([]byte(`{"type":"Topology","arcs":[` + arc + `],"objects":{"a":{"type":"LineString","arcs":[` + refs + `]}}}`))
	if err != nil || m.Cut != 1 || len(m.Elements) != 0 {
		t.Errorf("tope de vértices: %v %+v", err, m)
	}
	if _, err := Parse([]byte(`{"type":"Topology"}`)); err != ErrNotGeoJSON {
		t.Errorf("sin objetos: %v", err)
	}
}
