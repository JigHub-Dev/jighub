package vcodigo

import (
	"jighub/internal/escritura"
	"jighub/internal/porhacer"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"regexp"
	"strconv"
)

// MarkRow es una línea de la lista.
type MarkRow struct {
	porhacer.Mark
	Href      string // la línea, con su @N
	OpenIssue string // «Abrir issue» con el enlace puesto; "" si no puede
	Change    string // la página del cambio que la escribió, en su tronco
}

// MarkFileVM son las marcas seguidas de un archivo.
type MarkFileVM struct {
	Path string
	Href string
	Rows []MarkRow
}

// MarksVM es el dato de la página.
type MarksVM struct {
	vbase.Page
	Base      string
	Trunk     string // "" es principal
	Tx        uint64
	Dir, Tag  string
	Files     []MarkFileVM
	Total     int
	More      bool // hay más de las que se recogen
	Partial   bool // faltan archivos por mirar
	Unsigned  bool // alguna sin autoría
	Problem   string
	Failed    bool // el buscador no contestó o no lo hay: la página sale con 503
	Pg, Pages int
	PrevURL   string
	NextURL   string
}

func (vm MarksVM) PageURL(n int) string {
	q := url.Values{}
	if vm.Dir != "" {
		q.Set("ruta", vm.Dir)
	}
	if vm.Tag != "" {
		q.Set("marca", vm.Tag)
	}
	q.Set("en", vbase.At(vm.Tx))
	if vm.Trunk != "" {
		q.Set("tronco", vm.Trunk)
	}
	if n > 1 {
		q.Set("pagina", strconv.Itoa(n))
	}
	return vm.Base + "/por-hacer?" + q.Encode()
}

// point es el @N con su tronco delante si no es principal.
func (vm MarksVM) point(n uint64) string { return escritura.Point(vm.Trunk, n) }

var DottedHost = regexp.MustCompile(`\.[a-z]+(:\d+)?$`)
