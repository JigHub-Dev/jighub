package geojson

import "testing"

func TestMeridiano180(t *testing.T) {
	m := mustParse(t, `{"type":"LineString","coordinates":[[178,-17],[-178,-18]]}`)
	if m.West != 178 || m.East != -178 {
		t.Errorf("cruza el 180: %v a %v", m.West, m.East)
	}
	m = mustParse(t, `{"type":"Polygon","coordinates":[[[-180,-80],[180,-80],[180,80],[-180,80],[-180,-80]]]}`)
	if m.West != -180 || m.East != 180 {
		t.Errorf("el mundo entero: %v a %v", m.West, m.East)
	}
	m = mustParse(t, `{"type":"MultiPoint","coordinates":[[-100,0],[100,0]]}`)
	if m.West != -100 || m.East != 100 {
		t.Errorf("lejos del 180 no se mueve: %v a %v", m.West, m.East)
	}
}
