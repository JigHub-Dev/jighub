package web_test

import (
	"strings"
	"testing"
)

// El archivo es de cualquiera: nombres y propiedades salen escapados, los enlaces no se activan y hay vuelta al código.
func TestVisorMapa(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"sitios.geojson": []byte(`{"type":"FeatureCollection","features":[
		 {"type":"Feature","properties":{"name":"<img src=x onerror=alert(1)>","url":"javascript:alert(1)","web":"https://ejemplo.invalid/x"},"geometry":{"type":"Point","coordinates":[-74,4]}},
		 {"type":"Feature","properties":{"name":"Fuera"},"geometry":{"type":"Point","coordinates":[900,4]}}]}`),
		"roto.geojson": []byte(`{"type":`),
		"otro.geojson": []byte(`{"a":1}`),
	})
	b := body(e.get(t, "/equipo/jig/archivo/sitios.geojson"))
	mustContain(t, "mapa", b, `data-island="mapa"`, `class="mapa-dibujo"`, `class="geo-punto"`, "&lt;img src=x onerror=alert(1)&gt;",
		"javascript:alert(1)", "1 posición se descartó", "1 elemento no tiene", "2 elementos", `class="conmutador"`, "?fuente=1")
	mustNotContain(t, "mapa", b, "<img src=x", `href="javascript:`, `href="https://ejemplo.invalid`)
	b = body(e.get(t, "/equipo/jig/archivo/sitios.geojson?fuente=1"))
	mustContain(t, "código", b, `id="L1"`, `aria-current="page">Código`)
	mustNotContain(t, "código", b, "mapa-dibujo")
	b = body(e.get(t, "/equipo/jig/archivo/roto.geojson"))
	mustContain(t, "roto", b, "el JSON no es válido", `id="L1"`)
	b = body(e.get(t, "/equipo/jig/archivo/otro.geojson"))
	mustContain(t, "no es GeoJSON", b, "no es un GeoJSON")
	if strings.Contains(b, "mapa-dibujo") {
		t.Error("un JSON cualquiera no debe dibujarse")
	}
}
