package vcomunidad

import (
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const StartersPath = "/para-empezar"

// startersScoped añade a una dirección de «Para empezar» que se mira todo lo que se puede leer.
func StartersScoped(href string, everywhere bool) string {
	switch {
	case !everywhere:
		return href
	case href == StartersPath:
		return href + "?donde=todo"
	}
	return href + "&donde=todo"
}

// FilterChip es una opción de filtro: un enlace que lo pone o lo quita.
type FilterChip struct {
	Label, Href, N string
	On             bool
}

// StartersVM es la pantalla «Para empezar».
type StartersVM struct {
	vbase.Page
	ForAgents bool
	Label     string // la etiqueta de la pestaña abierta
	// Org (nombre corto) deja solo las de esa organización; OrgName es como se llama.
	Org, OrgName string
	Rows         []StarterRowVM
	Total        int
	Language     string
	Languages    []FilterChip
	ClearHref    string // la misma pestaña sin filtro de lenguaje
	Prev         string
	Next         string
	FirstHref    string // puesto solo si la página pedida queda más allá de la última: la primera de la misma vista
	// Everywhere: con sesión, además de lo público, lo interno y privado que se puede leer (?donde=todo).
	Everywhere bool
	ScopeHref  string // pone o quita Everywhere; vacía sin sesión
}

// StarterRowVM es una issue de la lista.
type StarterRowVM struct {
	Project, ProjectHref string
	Title, Href, Ref     string
	Labels               []ui.LabelProps
	At                   time.Time
	Comments             int
}

// startersHref arma la dirección de una vista de «Para empezar» sin los valores por defecto.
func StartersHref(forAgents bool, lang string, page int) string {
	v := url.Values{}
	if forAgents {
		v.Set("para", "agentes")
	}
	if lang != "" {
		v.Set("lenguaje", lang)
	}
	if page > 1 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return StartersPath
	}
	return StartersPath + "?" + v.Encode()
}

// inOrg deja una dirección de «Para empezar» dentro de la organización que se está mirando.
func InOrg(href, org string) string {
	if org == "" {
		return href
	}
	sep := "?"
	if strings.Contains(href, "?") {
		sep = "&"
	}
	return href + sep + "organizacion=" + url.QueryEscape(org)
}

func startersTabsIn(vm StartersVM) []ui.TabItem {
	items := startersTabs(vm.Language, vm.Everywhere)
	for i := range items {
		items[i].Href = InOrg(items[i].Href, vm.Org)
	}
	return items
}
