package vtrabajo

import (
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"time"
)

// OrgAllDiscVM es la lista de las discusiones de una organización.
type OrgAllDiscVM struct {
	Page       vbase.Page
	Org        store.Organization
	Base       string // /orgs/{org}/todas-las-discusiones
	View       string // "" todas, "anuncios", "sin-responder"
	Text       string
	Total      int // -1 si la página pedida cae pasado el final
	Rows       []OrgAllDiscRow
	Prev, Next string
	Problem    string // por qué no se pudo buscar
	Saved      vbase.SavedSearchesVM
}

// OrgAllDiscRow es una discusión de la lista.
type OrgAllDiscRow struct {
	Title, Href, Project, Category, Author, Snippet string
	Closed                                          bool
	Answered                                        *bool // nil si no es una pregunta
	At                                              time.Time
}

// orgAllDiscHref es la dirección de una vista y una página, con lo escrito en el buscador.
func OrgAllDiscHref(vm OrgAllDiscVM, view string, page int) string {
	q := url.Values{}
	if view != "" {
		q.Set("ver", view)
	}
	if vm.Text != "" {
		q.Set("q", vm.Text)
	}
	if page > 1 {
		q.Set("pagina", strconv.Itoa(page))
	}
	if len(q) == 0 {
		return vm.Base
	}
	return vm.Base + "?" + q.Encode()
}
