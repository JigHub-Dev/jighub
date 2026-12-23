package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// GlobalSymbolsVM es el dato de la página.
type GlobalSymbolsVM struct {
	vbase.Page
	Q        string
	Prefix   bool
	Kind     string
	Kinds    []SymKindOption
	Done     bool
	Err      string
	Headline string
	Found    []GlobalSymbolRow
	Notes    []string
	Skipped  []vbase.GlobalCodeSkipVM
	NextURL  string
	FirstURL string
}

// SymKindOption es una opción del desplegable de tipos.
type SymKindOption struct {
	Value, Label string
	Selected     bool
}

// GlobalSymbolRow es una definición en un proyecto.
type GlobalSymbolRow struct {
	Project     string
	ProjectHref string
	Href        string
	Path        string
	Line        int
	Kind        string
	KindLabel   string
	Name        string
	Scope       string
	Sig         string
}
