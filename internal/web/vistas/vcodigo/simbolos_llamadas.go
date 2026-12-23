package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// SymCallsVM es un nivel de la jerarquía.
type SymCallsVM struct {
	vbase.Page
	Name       string
	Callees    bool // a qué llama; sin él, quién la llama
	At         string
	Target     *SymRow
	Candidates []SymCallChoice // hay varias definiciones y no se ha dicho cuál
	Entries    []SymCallEntry
	Outside    []string
	More       bool
	Partial    bool
	Left       int
	Paths      bool // el índice de rutas todavía no llega a este @N
	CallersURL string
	CalleesURL string
}

// SymCallChoice es una definición entre varias del mismo nombre.
type SymCallChoice struct {
	Row SymRow
	URL string
}

// SymCallEntry es quien llama o a quien se llama.
type SymCallEntry struct {
	Row      SymRow // Name vacío: código fuera de una función
	Others   []SymRow
	Possible bool
	Why      string
	Count    int
	Sites    []vbase.SymOccVM
	URL      string // la página de su nivel; "" si no se puede seguir
	PartURL  string // lo que se pide al desplegarla
}
