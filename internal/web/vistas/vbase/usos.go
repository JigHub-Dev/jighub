package vbase

// SymUsesVM es el dato de la página y del fragmento.
type SymUsesVM struct {
	Page
	Partial    bool // fragmento del panel
	Name       string
	Project    string // «organización/proyecto» donde se define
	Base       string
	Def        string // ruta:línea de la definición
	DefHref    string
	Package    string
	Note       string // por qué no se buscó
	Err        string
	Choices    []SymUsesChoice // el nombre se define en varios archivos: hay que elegir
	Headline   string
	Projects   []SymUsesProjectVM
	Unsearched []GlobalCodeSkipVM
	Stopped    string
	NextURL    string
	FirstURL   string
	TextURL    string // el nombre como texto en el código de todos los proyectos
}

// SymUsesChoice es una de las definiciones entre las que elegir.
type SymUsesChoice struct{ Where, Href string }

// SymUsesProjectVM es un proyecto que lo usa.
type SymUsesProjectVM struct {
	Name  string
	Href  string
	Tx    uint64
	Note  string
	Files []SymUsesFileVM
}

// SymUsesFileVM son los usos de un archivo.
type SymUsesFileVM struct {
	Path    string
	Href    string
	Sure    bool
	Why     string
	Count   int
	Imports []SymOccVM
	Lines   []SymOccVM
}
