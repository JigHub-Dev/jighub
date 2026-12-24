package vbase

import (
	"github.com/a-h/templ"
	"net/url"
	"time"
)

// GlobalChangesVM es el dato de la página.
type GlobalChangesVM struct {
	Page
	Q string

	Done               bool // se buscó
	ErrReason, ErrHint string

	Headline   string
	Summary    string
	Stopped    string
	Projects   []GlobalChangesProjectVM
	Unsearched []GlobalCodeSkipVM
	NextURL    string
	FirstURL   string
}

// GlobalChangesProjectVM es un proyecto con cambios hallados.
type GlobalChangesProjectVM struct {
	Name     string
	Href     string
	TrunkURL string // la misma búsqueda en su Tronco
	OlderURL string // lo anterior a lo que se ve; "" si no queda
	Rows     []GlobalChangeRow
}

// GlobalChangeRow es un cambio.
type GlobalChangeRow struct {
	Tx     uint64
	Href   string
	Kind   string // "" | reversión | importación
	Agent  string
	Motive string
	Task   string
	At     time.Time
	Notes  bool   // la coincidencia está en las notas largas
	Aparte string // como en TrunkRow
	// Refs son las referencias automáticas del motivo, que ya es un enlace: van a su lado.
	Refs templ.Component
}

// globalChangesHref es la búsqueda de un texto en los cambios de todos los proyectos.
func GlobalChangesHref(q string) string {
	if q == "" {
		return "/buscar/cambios"
	}
	return "/buscar/cambios?" + url.Values{"q": {q}}.Encode()
}
