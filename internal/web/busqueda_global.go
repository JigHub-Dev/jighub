package web

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/ui"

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
		{Key: "temas", Label: "Temas"},
		{Key: "personas", Label: "Personas y agentes"},
		{Key: "orgs", Label: "Organizaciones"},
	}
	for i := range tabs {
		tabs[i].Href = searchHref(tabs[i].Key, vm.Text)
		if k := tabs[i].Key; k == "todo" || k == "personas" { // el filtro «Ocultar agentes» solo afecta a las personas
			tabs[i].Href = withAgentsParam(tabs[i].Href, vm.AgentFilter.On)
		}
		tabs[i].Count = vm.Counts[tabs[i].Key]
	}
	return tabs
}
