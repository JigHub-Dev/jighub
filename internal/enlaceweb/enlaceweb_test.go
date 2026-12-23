package enlaceweb

import (
	"errors"
	"reflect"
	"testing"
)

const s = "https://hub.example.com"

func TestLeer(t *testing.T) {
	for enlace, want := range map[string]Enlace{
		s + "/o/p":                                                  {Clase: Proyecto, Proyecto: "o/p"},
		s + "/o/p/archivo/@7/src/a.go#L3-L9":                        {Clase: Archivo, Proyecto: "o/p", Ruta: "src/a.go", Cambio: "7", Lineas: "3-9"},
		s + "/o/p/archivo/v1~x@12/a%20b.md#L4":                      {Clase: Archivo, Proyecto: "o/p", Ruta: "a b.md", Cambio: "12", Tronco: "v1/x", Lineas: "4"},
		s + "/o/p/arbol/@7/docs":                                    {Clase: Carpeta, Proyecto: "o/p", Ruta: "docs", Cambio: "7"},
		s + "/o/p/arbol/@7/":                                        {Clase: Carpeta, Proyecto: "o/p", Cambio: "7"},
		s + "/o/p/crudo/@7/a.go":                                    {Clase: Archivo, Proyecto: "o/p", Ruta: "a.go", Cambio: "7"},
		"[a.go @7](" + s + "/o/p/archivo/@7/a.go)":                  {Clase: Archivo, Proyecto: "o/p", Ruta: "a.go", Cambio: "7"},
		"<" + s + "/o/p/cambio/12>":                                 {Clase: Cambio, Proyecto: "o/p", ID: "12"},
		s + "/o/p/cambio/12?tronco=v1#archivo=a%2Fb.go&linea=n3-n5": {Clase: Cambio, Proyecto: "o/p", ID: "12", Tronco: "v1", Ruta: "a/b.go", Lineas: "n3-n5"},
		s + "/o/p/cambio/12/sugerencias":                            {Clase: Cambio, Proyecto: "o/p", ID: "12", Vista: "sugerencias"},
		s + "/o/p/comparar/@3..@9?ruta=src":                         {Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9", Ruta: "src"},
		s + "/o/p/comparar/v1@3..9":                                 {Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9", Tronco: "v1"},
		s + "/o/p/comparar/v1@3..principal@9":                       {Clase: Comparacion, Proyecto: "o/p", Desde: "3", Hasta: "9", Tronco: "v1", TroncoHasta: "principal"},
		s + "/o/p/propuestas/4#c-0b9c":                              {Clase: Propuesta, Proyecto: "o/p", ID: "4", Comentario: "0b9c"},
		s + "/o/p/propuestas?q=is%3Aaprobada":                       {Clase: Propuestas, Proyecto: "o/p", Consulta: "is:aprobada"},
		s + "/o/p/issues/3":                                         {Clase: Issue, Proyecto: "o/p", ID: "3"},
		s + "/o/p/discusiones/5":                                    {Clase: Discusion, Proyecto: "o/p", ID: "5"},
		s + "/o/p/wiki/inicio/version/2":                            {Clase: Pagina, Proyecto: "o/p", ID: "inicio", Revision: "2"},
		s + "/o/p/tareas/ejecuciones/ab-12/registro":                {Clase: Ejecucion, Proyecto: "o/p", ID: "ab-12", Vista: "registro"},
		s + "/o/p/verificacion/prueba?nombre=pkg%3A%3ATestX":        {Clase: Prueba, Proyecto: "o/p", ID: "pkg::TestX"},
		s + "/o/p/buscar?q=func+abrir":                              {Clase: Busqueda, Proyecto: "o/p", Consulta: "func abrir"},
		s + "/o/p/versiones/v1.2.0":                                 {Clase: Version, Proyecto: "o/p", ID: "v1.2.0"},
		s + "/o/p/incidentes/7/informe":                             {Clase: Incidente, Proyecto: "o/p", ID: "7", Vista: "informe"},
		s + "/fragmentos/AbCd/archivo/n.md":                         {Clase: Fragmento, ID: "AbCd", Ruta: "n.md"},
		s + "/issues?q=is%3Aopen":                                   {Clase: Busqueda, Vista: EnIssues, Consulta: "is:open"},
		s + "/buscar/codigo?q=TODO&re=1":                            {Clase: Busqueda, Vista: EnCodigo, Consulta: "TODO", Filtros: map[string]string{"re": "1"}},
	} {
		if got, err := Leer(s, enlace); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", enlace, got, err)
		}
	}
}

func TestLeerRechaza(t *testing.T) {
	for _, otro := range []string{
		"https://otro.example.com/o/p/issues/3", "http://hub.example.com/o/p/issues/3", "https://hub.example.com.evil.test/o/p",
		"https://x@hub.example.com/o/p/archivo/@7/a.go", "//hub.example.com/o/p", "/o/p/issues/3", "src/a.go", "",
	} {
		if got, err := Leer(s, otro); !errors.Is(err, ErrOtroServidor) {
			t.Errorf("%s: %+v %v", otro, got, err)
		}
	}
	for _, malo := range []string{
		s, s + "/o", s + "/o/p/archivo/@7/..%2Fx", s + "/o/p/archivo/@7/%2e%2e/x", s + "/o/p/archivo", s + "/o/p/ajustes",
		s + "/o/p/issues/nuevo", s + "/o/p/issues/-1", s + "/o/p/buscar?q=a%00b", s + "/o/p/wiki/-/borradas", s + "/o/p/versiones/nueva",
	} {
		if got, err := Leer(s, malo); !errors.Is(err, ErrNoSeLee) {
			t.Errorf("%s: %+v %v", malo, got, err)
		}
	}
	if _, err := Leer("", "https://hub.example.com/o/p"); !errors.Is(err, ErrOtroServidor) {
		t.Errorf("sin servidor: %v", err)
	}
}
