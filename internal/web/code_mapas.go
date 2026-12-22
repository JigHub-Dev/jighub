package web

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"jighub/internal/geojson"
	"jighub/internal/store"
)

// visorGeo dibuja un .geojson en la página (docs/diseno/MAPAS-GEOJSON.md). El archivo es de cualquiera: internal/geojson lo
// acota y aquí solo sale como números en los trazos y como texto en los nombres y las propiedades.
func (s *Server) visorGeo(ctx context.Context, vm *FileVM, p store.Project, rel string) bool {
	if vm.Source {
		vm.V.Alt = vm.Info.Size <= geojson.MaxBytes
		return false
	}
	if vm.Info.Size > geojson.MaxBytes {
		return vm.fall("El archivo pesa %s: es demasiado grande para dibujarlo (el tope es %s). Se muestran las primeras líneas del código.", humanSize(vm.Size), humanSize(geojson.MaxBytes))
	}
	key := "mapa:" + jigKey(p) + ":" + vm.Info.Hash
	m, err := memo(s.cache, key, forever, func() (*geojson.Map, error) {
		data, _, err := s.jd.ReadFile(ctx, p.JigdProject, vm.Ref.Tx, rel, geojson.MaxBytes)
		if err != nil {
			return nil, err
		}
		return geojson.Parse(data)
	})
	if err != nil {
		if errors.Is(err, geojson.ErrNotGeoJSON) || errors.Is(err, geojson.ErrSyntax) || errors.Is(err, geojson.ErrTooBig) {
			return vm.fall("No se puede dibujar: %s Se muestra el código.", capitalizeEnd(err.Error()))
		}
		return vm.fall("%s Se muestra el código.", jsonProblem(err))
	}
	vm.Kind, vm.BState = KindGeo, BlameNone
	vm.V.Alt = true
	vm.V.Geo = m
	vm.V.Meta = pluralMiles(m.Total, "elemento", "elementos") + " · " + humanSize(vm.Size)
	s.fillAuthor(ctx, vm, p)
	return true
}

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
			pluralMiles(m.Cut, "elemento quedó", "elementos quedaron"), thousands(geojson.MaxElements), thousands(geojson.MaxVertices)))
	}
	if m.Discarded > 0 {
		out = append(out, pluralMiles(m.Discarded, "posición se descartó", "posiciones se descartaron")+
			" por no ser un par de números con longitud entre -180 y 180 y latitud entre -90 y 90. Si el archivo usa otra proyección (en metros), aquí no se puede dibujar.")
	}
	if m.Empty > 0 {
		out = append(out, pluralMiles(m.Empty, "elemento no tiene", "elementos no tienen")+" ninguna geometría que dibujar.")
	}
	if m.Deep {
		out = append(out, fmt.Sprintf("Hay colecciones de geometrías anidadas más de %d veces: lo de más adentro no se dibuja.", geojson.MaxDepth))
	}
	if m.PropsCut {
		out = append(out, "Las propiedades pasan del tope de la página: de algunos elementos se ven solo en parte o ninguna.")
	}
	return out
}
