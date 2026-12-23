package vcodigo

import (
	"jighub/internal/symbols"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// SymRow es una definición lista para mostrar.
type SymRow struct {
	Name      string
	Kind      string
	KindLabel string
	Lang      string
	LangLabel string
	Path      string
	Line      int
	Scope     string
	Sig       string
	Href      string
	Why       *SymWhy // último cambio que escribió la definición (solo en el panel)
	UsesURL   string  // sus usos en otros proyectos ("" sin sesión o si el lenguaje no se analiza)
	Match     string  // elegida por el tipo del valor: symbols.MatchSure, symbols.MatchPossible o ""
	CallsURL  string  // quién la llama y a qué llama ("" si no es algo que se llame)
}

// SymDefsVM es el contenido del panel «Definiciones de X».
type SymDefsVM struct {
	Name    string
	Rows    []SymRow
	More    bool
	Left    int  // archivos del @N que aún no están indexados
	Paths   bool // el índice de rutas todavía no llega a este @N
	RefsURL string
	At      uint64
	Base    string
	AtTip   bool
	SymURL  string
	OutURL  string           // su definición en otros proyectos, si el archivo que se mira lo importa de fuera
	Recv    symbols.Receiver // el valor sobre el que se llama, si se sabe su tipo y alguna candidata es de él
}

// SymRefFileVM agrupa las apariciones de un archivo.
type SymRefFileVM struct {
	Path  string
	Href  string
	Occ   []vbase.SymOccVM
	Count int
	More  int
	Why   *SymWhy // último cambio del archivo
}

// SymRefsVM es el contenido de «Referencias».
type SymRefsVM struct {
	Name      string
	Files     []SymRefFileVM
	Total     int
	MoreFiles bool
	Capped    bool
	At        uint64
	Paths     bool // el índice de rutas todavía no llega a este @N
	Err       string
	TextURL   string // la misma palabra en la búsqueda de texto exacto (cuenta también comentarios y cadenas)
}

// SymWhy es el último cambio de una definición (o de un archivo), listo para pintar.
type SymWhy struct {
	Tx        uint64
	Href      string
	Agent     string
	Human     string
	Motive    string
	At        time.Time
	WholeFile bool
}

// SymOutlineRow es una fila del esquema del archivo.
type SymOutlineRow struct {
	Name      string
	KindLabel string
	Kind      string
	Line      int
	Scope     string
	Sig       string
	CallsURL  string
}

// SymOutlineVM es el contenido del panel «Símbolos» de un archivo.
type SymOutlineVM struct {
	Path  string
	Rows  []SymOutlineRow
	Lang  string
	Skip  string // motivo por el que el archivo no se indexa
	Known bool   // el lenguaje se entiende
	Err   string
	// Imports son las importaciones que llevan a algo del proyecto.
	Imports []SymImportRow
}

// SymOpt es una opción de un filtro.
type SymOpt struct {
	Value string
	Label string
	On    bool
}

// SymbolsVM es el dato de la página /simbolos.
type SymbolsVM struct {
	vbase.Page
	Base     string
	Q        string
	Contains bool
	Tx       uint64
	Tip      uint64
	AtTip    bool
	Rows     []SymRow
	More     bool
	Exact    string // nombre que coincide exactamente con la consulta y tiene definiciones
	Refs     *SymRefsVM
	Trunk    string // el tronco de versión que se mira; "" es principal
	Partial  bool   // en otro tronco, árbol tan grande que quedaron carpetas sin listar
	Totals   symbols.Totals
	Left     int
	Paths    bool
	Kinds    []SymOpt
	Langs    []SymOpt
	Filtered bool
	Cover    symbols.Coverage // lo que se saltó o quedó fuera: se dice
}
