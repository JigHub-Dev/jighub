package vbase

import (
	"fmt"
	"jighub/internal/geojson"
	"strconv"
)

// geoName es cómo se llama un elemento en la lista y en el dibujo.
func geoName(i int, e geojson.Element) string {
	if e.Name != "" {
		return e.Name
	}
	return "Elemento " + strconv.Itoa(i+1)
}

// geoExtent dice qué trozo del mundo abarca lo dibujado.
func geoExtent(m *geojson.Map) string {
	return fmt.Sprintf("Longitud %s a %s, latitud %s a %s.", degrees(m.West), degrees(m.East), degrees(m.South), degrees(m.North))
}

func degrees(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) + "°" }

// geoNotices es lo que se recortó o descartó, para decirlo.
func geoNotices(m *geojson.Map) []string {
	var out []string
	if m.Cut > 0 {
		out = append(out, fmt.Sprintf("%s sin dibujar: el tope es %s elementos y %s vértices. El archivo entero está en Código.",
			PluralMiles(m.Cut, "elemento quedó", "elementos quedaron"), Thousands(geojson.MaxElements), Thousands(geojson.MaxVertices)))
	}
	if m.Discarded > 0 {
		out = append(out, PluralMiles(m.Discarded, "posición se descartó", "posiciones se descartaron")+
			" por no ser un par de números con longitud entre -180 y 180 y latitud entre -90 y 90. Si el archivo usa otra proyección (en metros), aquí no se puede dibujar.")
	}
	if m.Empty > 0 {
		out = append(out, PluralMiles(m.Empty, "elemento no tiene", "elementos no tienen")+" ninguna geometría que dibujar.")
	}
	if m.Deep {
		out = append(out, fmt.Sprintf("Hay colecciones de geometrías anidadas más de %d veces: lo de más adentro no se dibuja.", geojson.MaxDepth))
	}
	if m.PropsCut {
		out = append(out, "Las propiedades pasan del tope de la página: de algunos elementos se ven solo en parte o ninguna.")
	}
	return out
}
