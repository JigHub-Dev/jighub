package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// SymDefOutVM es el dato de la página y del fragmento.
type SymDefOutVM struct {
	vbase.Page
	Partial    bool
	Name       string
	Project    string // «organización/proyecto» desde el que se pregunta
	Base       string
	From       string // ruta[:línea] del archivo que pregunta
	FromHref   string
	Note       string
	Err        string
	Headline   string
	Found      []SymDefOutRow
	Unsearched []vbase.GlobalCodeSkipVM
	Stopped    string
	NextURL    string
	FirstURL   string
	TextURL    string
}

// SymDefOutRow es una definición en otro proyecto.
type SymDefOutRow struct {
	Project   string
	Href      string // la definición
	Path      string
	Line      int
	Kind      string
	KindLabel string
	Scope     string
	Sig       string
	Package   string
	Sure      bool
	Why       string
	Imports   []vbase.SymOccVM // en el archivo que pregunta
	Change    *SymWhy
	UsesURL   string // quién la usa, en todos los proyectos (así se vuelve a sus usos)
	LocalURL  string // sus usos dentro de su propio proyecto
}
