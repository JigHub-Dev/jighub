package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// GlobalCodeVM es el dato de la página.
type GlobalCodeVM struct {
	vbase.Page
	Q                 string
	Regex, Case, Word bool
	Names             bool // solo nombres de archivo

	Done               bool // se buscó
	ErrReason, ErrHint string

	Headline   string
	Summary    string
	Stopped    string // por qué no se llegó a todos los de esta tanda
	Projects   []GlobalCodeProjectVM
	Unsearched []vbase.GlobalCodeSkipVM
	NextURL    string
	FirstURL   string // volver a los primeros, cuando se está siguiendo
	Short      bool
}

// GlobalCodeProjectVM es un proyecto con coincidencias.
type GlobalCodeProjectVM struct {
	Name      string
	Href      string
	SearchURL string // la misma búsqueda en el proyecto, con todas sus coincidencias
	Tx        uint64
	Note      string
	Files     []TextFileVM
	Named     []NamedHit // buscando solo nombres, en vez de Files
}

// globalCodeHref es la búsqueda de código en todos los proyectos de un texto.
func GlobalCodeHref(q string) string {
	if q == "" {
		return "/buscar/codigo"
	}
	return "/buscar/codigo?" + url.Values{"q": {q}}.Encode()
}

// params son la consulta y sus opciones, sin desde dónde.
func (vm GlobalCodeVM) Params(q string) url.Values {
	v := url.Values{"q": {q}}
	if vm.Regex {
		v.Set("re", "1")
	}
	if vm.Case {
		v.Set("may", "1")
	}
	if vm.Word {
		v.Set("pal", "1")
	}
	if vm.Names {
		v.Set("nombres", "1")
	}
	return v
}
