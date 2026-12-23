package api

// La ayuda por la API: las mismas páginas de /ayuda, ya adaptadas a lo que esta instalación tiene apagado. Las monta
// internal/web, que las lee del binario; aquí solo se sirven. Es pública, como en la web, y no lee nada de ningún proyecto.

import (
	"net/http"
	"strings"
)

const (
	helpIndexRoute = "GET /api/v1/help"
	helpPageRoute  = "GET /api/v1/help/{page}"
	// helpQueryMax son los caracteres que se miran de una búsqueda, los mismos que en la web.
	helpQueryMax = 80
)

// HelpDoc es una página de la ayuda.
type HelpDoc struct {
	Page    string `json:"page"` // su nombre: el final de /ayuda/<nombre>
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Group   string `json:"group"`
	URL     string `json:"url"`
	// Snippet es el trozo donde se encontró lo buscado.
	Snippet string `json:"snippet,omitempty"`
	// Section y Anchor son el apartado: en una búsqueda, donde está lo buscado; al leer uno solo, ese.
	Section string `json:"section,omitempty"`
	Anchor  string `json:"anchor,omitempty"`
	// Body es el texto en markdown; solo al pedir una página.
	Body string `json:"body,omitempty"`
}

// HelpSource da las páginas de la instalación. Search con texto vacío devuelve el índice entero, en su orden.
type HelpSource struct {
	Search func(q string) []HelpDoc
	Page   func(name string) (HelpDoc, bool)
	// Section es un solo apartado de una página, por su ancla.
	Section func(name, anchor string) (HelpDoc, bool)
}

// SetHelp lo conecta la web al montar /ayuda.
func (a *API) SetHelp(h HelpSource) { a.help = h }

type helpListJSON struct {
	Query string    `json:"query,omitempty"`
	Data  []HelpDoc `json:"data"`
}

func init() {
	docs[helpIndexRoute] = opDoc{Tag: tRef, Summary: "Índice de la ayuda y búsqueda", Public: true, Resp: helpListJSON{},
		Query: []Param{{Name: "q", In: "query", Type: "string", Desc: "Palabras a buscar en título, resumen y texto (todas a la vez, sin distinguir tildes ni mayúsculas). Sin `q`, el índice entero."}},
		Desc:  "Las páginas de la ayuda de esta instalación, sin lo que tiene apagado. No necesita token."}
	docs[helpPageRoute] = opDoc{Tag: tRef, Summary: "Una página de la ayuda", Public: true, Resp: HelpDoc{},
		Query: []Param{{Name: "section", In: "query", Type: "string", Desc: "El ancla de un apartado (`anchor` de la búsqueda, o lo que va tras `#` en un enlace): solo ese apartado, con sus subapartados."}},
		Desc:  "La página en markdown, entera o un apartado. Los enlaces `/ayuda/<nombre>` son otras páginas de esta misma ruta. No necesita token."}
}

func (a *API) registerHelp() {
	a.handle(helpIndexRoute, a.any(a.helpIndex))
	a.handle(helpPageRoute, a.any(a.helpPage))
}

func (a *API) helpReady(w http.ResponseWriter) bool {
	if a.help.Search == nil || a.help.Page == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no tiene la ayuda conectada.")
		return false
	}
	return true
}

func (a *API) helpView(d HelpDoc) HelpDoc {
	d.URL = a.webURL("/ayuda/" + d.Page)
	if d.Anchor != "" {
		d.URL += "#" + d.Anchor
	}
	return d
}

func (a *API) helpIndex(w http.ResponseWriter, r *http.Request, _ caller) {
	if !a.helpReady(w) {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if rs := []rune(q); len(rs) > helpQueryMax {
		q = string(rs[:helpQueryMax])
	}
	out := helpListJSON{Query: q, Data: []HelpDoc{}}
	for _, d := range a.help.Search(q) {
		out.Data = append(out.Data, a.helpView(d))
	}
	ok(w, out)
}

func (a *API) helpPage(w http.ResponseWriter, r *http.Request, _ caller) {
	if !a.helpReady(w) {
		return
	}
	d, found := a.help.Page(r.PathValue("page"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No hay ninguna página de ayuda con ese nombre. GET /api/v1/help las lista.")
		return
	}
	if anchor := strings.TrimSpace(r.URL.Query().Get("section")); anchor != "" {
		if a.help.Section != nil {
			d, found = a.help.Section(d.Page, anchor)
		}
		if a.help.Section == nil || !found {
			fail(w, http.StatusNotFound, "not_found", "Esa página no tiene ese apartado. Sin section se lee entera.")
			return
		}
	}
	ok(w, a.helpView(d))
}
