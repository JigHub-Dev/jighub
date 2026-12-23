package web

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/wiki"

	"github.com/google/uuid"
)

// Búsqueda global ampliada (docs/COMUNIDAD-WEB.md, «Búsqueda global»): además de proyectos, personas y organizaciones, busca
// discusiones (título y texto) y temas, con una pestaña y un recuento por tipo.

const (
	searchPeopleLimit = 20
	searchOrgsLimit   = 10
	searchTopicsLimit = 30
	searchDiscsAll    = 25 // en su pestaña
	searchDiscsTodo   = 6  // en «Todo»; el resto, tras el enlace «Ver las N discusiones»
	searchTopicsTodo  = 12
	searchWikiAll     = 25 // en su pestaña
	searchWikiTodo    = 6
)

// DiscussionHitVM es una discusión en los resultados.
type DiscussionHitVM struct {
	Href, Title, Where, Category, Author, Snippet string
	AuthorAgent                                   bool
	At                                            time.Time
}

// searchDiscussionsAndTopics busca las discusiones y los temas de vm.Text. Las discusiones salen solo de proyectos públicos que
// quien mira puede leer, sin las ocultas ni las de cuentas que bloqueó: lo que no puede ver no aparece ni cuenta.
func (s *Server) searchDiscussionsAndTopics(r *http.Request, viewer *store.User, vm *GlobalSearchVM) {
	ctx := r.Context()
	ps, _ := s.visibleProjects(ctx, viewer)
	ids := make([]uuid.UUID, 0, len(ps))
	for _, p := range ps {
		if p.Visibility == "public" {
			ids = append(ids, p.ID)
		}
	}
	var root *uuid.UUID
	if viewer != nil {
		id := community.Root(*viewer)
		root = &id
	}
	limit := searchDiscsAll
	if vm.Kind == "todo" {
		limit = searchDiscsTodo
	}
	if filter, err := codesearch.ParseDiscussionQuery(vm.Text); err != nil {
		vm.DiscProblem = err.Error()
		return
	} else if filter.Qualified {
		s.searchFilteredDiscussions(r, viewer, vm, ids, filter, limit)
		return
	}
	hits, total, _ := s.com.SearchDiscussions(ctx, ids, root, vm.Text, limit)
	vm.DiscTotal = total
	for _, h := range hits {
		base := "/" + h.OrgSlug + "/" + h.ProjectSlug
		vm.Discussions = append(vm.Discussions, DiscussionHitVM{
			Href: base + "/discusiones/" + strconv.Itoa(h.Number), Title: h.Title, Where: ui.FullName(h.OrgSlug, h.ProjectSlug),
			Category: h.Category, Author: h.Author, AuthorAgent: s.esAgente(ctx, h.Author), Snippet: h.Snippet, At: h.At,
		})
	}
	vm.Topics, _ = s.com.SearchTopics(ctx, vm.Text, searchTopicsLimit)
}

// searchFilteredDiscussions es la búsqueda con filtros (codesearch.ParseDiscussionQuery) sobre los proyectos públicos ids.
func (s *Server) searchFilteredDiscussions(r *http.Request, viewer *store.User, vm *GlobalSearchVM, ids []uuid.UUID, filter codesearch.DiscussionFilter, limit int) {
	ctx := r.Context()
	me := ""
	if viewer != nil {
		me = viewer.Handle
		id := viewer.ID
		filter.Viewer = &id
	}
	if err := filter.Resolve(ctx, s.q, me); err != nil {
		vm.DiscProblem = err.Error()
		return
	}
	found, total, err := codesearch.Discussions(ctx, s.pool, ids, filter, 0, limit)
	switch {
	case errors.Is(err, codesearch.ErrBusy):
		vm.DiscProblem = "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos."
	case errors.Is(err, codesearch.ErrQuota):
		vm.DiscProblem = "Gastaste tu tiempo de búsqueda de este minuto. " + codesearch.QuotaHint(err)
	case errors.Is(err, codesearch.ErrTicketsSlow):
		vm.DiscProblem = "La búsqueda tardó demasiado. Acótala más."
	case err != nil:
		slog.WarnContext(ctx, "búsqueda global: discusiones con filtros", "error", err)
		vm.DiscProblem = "No pudimos leer las discusiones."
	}
	vm.DiscTotal = total
	orgs := map[uuid.UUID]store.Organization{}
	projects := map[uuid.UUID]store.Project{}
	ps, _ := s.visibleProjects(ctx, viewer)
	for _, p := range ps {
		projects[p.ID] = p
	}
	for _, h := range found {
		p := projects[h.Project]
		org, seen := orgs[p.OrgID]
		if !seen {
			if org, err = s.q.GetOrg(ctx, p.OrgID); err != nil {
				continue
			}
			orgs[p.OrgID] = org
		}
		vm.Discussions = append(vm.Discussions, DiscussionHitVM{
			Href: "/" + org.Slug + "/" + p.Slug + "/discusiones/" + strconv.Itoa(h.Number), Title: h.Title, Where: ui.FullName(org.Slug, p.Slug),
			Category: h.Category, Author: h.Author, AuthorAgent: h.Kind == "agent", Snippet: h.Snippet, At: h.LastActivityAt,
		})
	}
}

// WikiHitVM es una página de wiki en los resultados.
type WikiHitVM struct{ Href, Title, Where, Snippet string }

// searchWiki busca vm.Text en las wikis de los proyectos que quien mira puede leer, en una sola consulta: de lo que no puede ver
// no sale ni cuenta nada. Como en la propia wiki, hacen falta dos caracteres.
func (s *Server) searchWiki(r *http.Request, viewer *store.User, vm *GlobalSearchVM) {
	if len([]rune(vm.Text)) < 2 {
		return
	}
	ctx := r.Context()
	_, ids := s.visibleProjects(ctx, viewer)
	limit := searchWikiAll
	if vm.Kind == "todo" {
		limit = searchWikiTodo
	}
	patterns, first := wiki.Terms(vm.Text)
	if len(patterns) == 0 {
		return
	}
	in := store.SearchWikiAcrossParams{ProjectIds: ids, Patterns: patterns, First: first, ViewerIds: []uuid.UUID{}, MaxRows: int32(limit)}
	if viewer != nil {
		root := community.Root(*viewer)
		in.Viewer, in.ViewerIds = &root, []uuid.UUID{root, viewer.ID}
	}
	rows, err := s.q.SearchWikiAcross(ctx, in)
	if err != nil {
		slog.Warn("búsqueda global: wiki", "error", err)
		return
	}
	for _, h := range rows {
		vm.WikiTotal = int(h.Total)
		vm.WikiHits = append(vm.WikiHits, WikiHitVM{Href: "/" + h.OrgSlug + "/" + h.ProjectSlug + "/wiki/" + h.Slug, Title: h.Title,
			Where: ui.FullName(h.OrgSlug, h.ProjectSlug), Snippet: h.Snippet})
	}
}

// capCount escribe un recuento acotado: «30+» si la lista llegó a su tope y puede haber más.
func capCount(n, limit int) string {
	if n >= limit {
		return strconv.Itoa(limit) + "+"
	}
	return strconv.Itoa(n)
}

// searchHref arma la dirección de una pestaña de la búsqueda; el texto va escapado.
func searchHref(kind, text string) string {
	v := url.Values{}
	if kind != "" && kind != "todo" {
		v.Set("tipo", kind)
	}
	v.Set("q", text)
	return "/buscar?" + v.Encode()
}

// globalSearchTabs son las pestañas por tipo, con su recuento cuando ya hay texto.
func globalSearchTabs(vm GlobalSearchVM) []ui.TabItem {
	tabs := []ui.TabItem{
		{Key: "todo", Label: "Todo"},
		{Key: "proyectos", Label: "Proyectos"},
		{Key: "discusiones", Label: "Discusiones"},
		{Key: "wiki", Label: "Wiki"},
		{Key: "temas", Label: "Temas"},
		{Key: "personas", Label: "Personas y agentes"},
		{Key: "orgs", Label: "Organizaciones"},
		{Key: "codigo", Label: "Código"},
		{Key: "cambios", Label: "Cambios"},
	}
	for i := range tabs {
		tabs[i].Href = searchHref(tabs[i].Key, vm.Text)
		if k := tabs[i].Key; k == "todo" || k == "personas" { // el filtro «Ocultar agentes» solo afecta a las personas
			tabs[i].Href = withAgentsParam(tabs[i].Href, vm.AgentFilter.On)
		}
		tabs[i].Count = vm.Counts[tabs[i].Key]
		if tabs[i].Key == "codigo" { // tiene su propia página, y no se cuenta: buscar en el código cuesta
			tabs[i].Href = globalCodeHref(vm.Text)
		}
		if tabs[i].Key == "cambios" { // igual que Código (cambios_global.go)
			tabs[i].Href = globalChangesHref(vm.Text)
		}
	}
	return tabs
}
