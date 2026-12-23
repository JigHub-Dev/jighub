package web

// «Para empezar» (/para-empezar, docs/COMUNIDAD-WEB.md): issues abiertas de proyectos públicos y listados con una de
// las dos etiquetas de entrada, para personas o para agentes, filtrables por lenguaje.

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

const startersPath = "/para-empezar"

// startersPageSize es cuántas issues entran en una página.
const startersPageSize = 30

// FilterChip es una opción de filtro: un enlace que lo pone o lo quita.
type FilterChip struct {
	Label, Href, N string
	On             bool
}

// StartersVM es la pantalla «Para empezar».
type StartersVM struct {
	Page
	ForAgents bool
	Label     string // la etiqueta de la pestaña abierta
	Rows      []StarterRowVM
	Total     int
	Language  string
	Languages []FilterChip
	ClearHref string // la misma pestaña sin filtro de lenguaje
	Prev      string
	Next      string
	FirstHref string // puesto solo si la página pedida queda más allá de la última: la primera de la misma vista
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
func startersHref(forAgents bool, lang string, page int) string {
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
		return startersPath
	}
	return startersPath + "?" + v.Encode()
}

func (s *Server) exploreStarters(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	var up *store.User
	if logged {
		up = &u
	}
	q := r.URL.Query()
	vm := StartersVM{ForAgents: q.Get("para") == "agentes", Label: labels.FirstChange, Language: community.CleanFilter(q.Get("lenguaje"))}
	if vm.ForAgents {
		vm.Label = labels.AgentReady
	}
	vm.Page = s.liteUser(w, r, up, "inicio", "Para empezar", Crumb{Label: "Para empezar"})
	pageN, _ := strconv.Atoi(q.Get("pagina"))
	pageN = min(max(pageN, 1), 1000)
	sq := community.StarterQuery{Label: vm.Label, Language: vm.Language, Limit: startersPageSize, Offset: (pageN - 1) * startersPageSize}
	if up != nil {
		root := community.Root(*up)
		sq.Viewer = &root
	}
	res, err := s.com.Starters(ctx, sq)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las issues para empezar", err.Error())
		return
	}
	vm.Total = res.Total
	for _, it := range res.Items {
		base := "/" + it.OrgSlug + "/" + it.ProjectSlug
		row := StarterRowVM{Project: ui.FullName(it.OrgSlug, it.ProjectSlug), ProjectHref: base, Title: it.Title,
			Href: base + "/issues/" + strconv.Itoa(int(it.Number)), Ref: "#" + strconv.Itoa(int(it.Number)), At: it.CreatedAt, Comments: it.Comments}
		for _, l := range it.Labels {
			row.Labels = append(row.Labels, ui.LabelProps{Name: l.Name, Color: l.Color})
		}
		vm.Rows = append(vm.Rows, row)
	}
	seen := false
	for _, o := range res.Languages {
		on := o.Value == vm.Language
		seen = seen || on
		next := o.Value
		if on {
			next = ""
		}
		vm.Languages = append(vm.Languages, FilterChip{Label: o.Value, N: itoaC(o.N), On: on, Href: startersHref(vm.ForAgents, next, 1)})
	}
	if vm.Language != "" && !seen { // un lenguaje de la URL que no está en la lista: sigue visible y se puede quitar
		vm.Languages = append([]FilterChip{{Label: vm.Language, On: true, Href: startersHref(vm.ForAgents, "", 1)}}, vm.Languages...)
	}
	vm.ClearHref = startersHref(vm.ForAgents, "", 1)
	if len(vm.Rows) == 0 && res.Total > 0 {
		vm.FirstHref = startersHref(vm.ForAgents, vm.Language, 1)
	}
	if pageN > 1 {
		vm.Prev = startersHref(vm.ForAgents, vm.Language, pageN-1)
	}
	if pageN*startersPageSize < res.Total {
		vm.Next = startersHref(vm.ForAgents, vm.Language, pageN+1)
	}
	canonPage := pageN
	if vm.Language != "" { // la canónica quita el lenguaje: la página N de lo filtrado no es la N de la lista entera
		canonPage = 1
	}
	vm.Meta = s.metaSite(up, "Issues para empezar en jighub",
		"Issues abiertas de proyectos públicos de jig marcadas para quien llega: personas y agentes.",
		startersHref(vm.ForAgents, "", canonPage), vm.Language != "" || vm.FirstHref != "")
	s.render(w, r, http.StatusOK, startersPage(vm))
}
