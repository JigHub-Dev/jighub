package enlaceweb

import (
	"reflect"
	"testing"
)

// Lo que se escribe se lee igual.
func TestDireccionEsLaInversaDeLeer(t *testing.T) {
	for _, e := range []Enlace{
		{Clase: Proyecto, Proyecto: "o/p"},
		{Clase: Archivo, Proyecto: "o/p", Ruta: "a b/#x.go", Cambio: "7", Lineas: "3-9"},
		{Clase: Archivo, Proyecto: "o/p", Ruta: "a.go", Tronco: "v1/x", Cambio: "12"},
		{Clase: Carpeta, Proyecto: "o/p", Ruta: "docs", Tronco: "v1"},
		{Clase: Cambio, Proyecto: "o/p", ID: "12", Tronco: "v1"},
		{Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9"},
		{Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9", Tronco: "v1"},
		{Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9", Tronco: "v1", TroncoHasta: "principal"},
		{Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9", TroncoHasta: "v2", Ruta: "src"},
		{Clase: Propuesta, Proyecto: "o/p", ID: "4"},
		{Clase: Issue, Proyecto: "o/p", ID: "3"},
		{Clase: Discusion, Proyecto: "o/p", ID: "5"},
		{Clase: Pagina, Proyecto: "o/p", ID: "inicio"},
		{Clase: Ejecucion, Proyecto: "o/p", ID: "ab-12"},
		{Clase: Version, Proyecto: "o/p", ID: "v1.2.0"},
		{Clase: Busqueda, Proyecto: "o/p", Consulta: "func abrir & más"},
		{Clase: Fragmento, ID: "AbCd"},
	} {
		dir, ok := Direccion(s, e)
		if !ok {
			t.Errorf("%+v: sin dirección", e)
			continue
		}
		if got, err := Leer(s, dir); err != nil || !reflect.DeepEqual(got, e) {
			t.Errorf("%s: %+v %v, se esperaba %+v", dir, got, err, e)
		}
	}
}
