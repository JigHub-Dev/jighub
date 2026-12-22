package web

// La memoria de la web cuenta bytes además de entradas: quinientas entradas grandes (archivos leídos, resultados de búsqueda,
// diffs) son gigas.

import (
	"reflect"
	"time"

	"jighub/internal/tope"
)

// maxCacheBytes es lo que retiene como mucho la memoria de la web, y maxLiveBytes la de los flujos en vivo; una entrada de más
// de un cuarto no se guarda (tope/reparto.go).
var (
	maxCacheBytes = int(tope.OwnCaches.Web)
	maxLiveBytes  = int(tope.OwnCaches.Live)
)

var locationType = reflect.TypeFor[*time.Location]() // compartida: no es de quien la apunta

// weigh estima los bytes que retiene un valor. Deja de sumar al pasar de maxCacheBytes.
func weigh(v reflect.Value, depth int) int {
	if depth > 10 {
		return 0
	}
	switch v.Kind() {
	case reflect.String:
		return v.Len()
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() || v.Type() == locationType {
			return 0
		}
		e := v.Elem()
		return int(e.Type().Size()) + weigh(e, depth+1)
	case reflect.Struct:
		n := 0
		for i := range v.NumField() {
			n += weigh(v.Field(i), depth+1)
		}
		return n
	case reflect.Slice, reflect.Array:
		n := 0
		if v.Kind() == reflect.Slice {
			n = v.Len() * int(v.Type().Elem().Size())
		}
		switch v.Type().Elem().Kind() {
		case reflect.String, reflect.Pointer, reflect.Interface, reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
			for i := 0; i < v.Len() && n <= maxCacheBytes; i++ {
				n += weigh(v.Index(i), depth+1)
			}
		}
		return n
	case reflect.Map:
		n := v.Len() * int(v.Type().Key().Size()+v.Type().Elem().Size())
		if !v.CanInterface() { // un mapa sin exportar no se puede recorrer: a ojo
			return n + v.Len()*64
		}
		for it := v.MapRange(); it.Next() && n <= maxCacheBytes; {
			n += weigh(it.Key(), depth+1) + weigh(it.Value(), depth+1)
		}
		return n
	}
	return 0
}
