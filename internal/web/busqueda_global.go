package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/wiki"

	"github.com/google/uuid"
	"jighub/internal/web/vistas/vcomunidad"
)

// Búsqueda global ampliada (docs/COMUNIDAD-WEB.md, «Búsqueda global»): además de proyectos, personas y organizaciones, busca
// discusiones (título y texto) y temas, con una pestaña y un recuento por tipo.

// searchDiscussionsAndTopics busca las discusiones y los temas de vm.Text. Las discusiones salen solo de proyectos públicos que
// quien mira puede leer, sin las ocultas ni las de cuentas que bloqueó: lo que no puede ver no aparece ni cuenta.
func (s *Server) searchDiscussionsAndTopics(r *http.Request, viewer *store.User, vm *vcomunidad.GlobalSearchVM) {
	ctx := r.Context()
	ps, _, err := s.readableProjects(ctx, viewer)
	searchFailed(ctx, vm, "discusiones", err)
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
	limit := vcomunidad.SearchDiscsAll
	if vm.Kind == "todo" {
		limit = vcomunidad.SearchDiscsTodo
	}
	if filter, err := codesearch.ParseDiscussionQuery(vm.Text); err != nil {
		vm.DiscProblem = idioma.Mensaje(ctx, err)
		return
	} else if filter.Qualified {
		s.searchFilteredDiscussions(r, viewer, vm, ids, filter, limit)
		return
	}
	hits, total, err := s.com.SearchDiscussions(ctx, ids, root, vm.Text, limit)
	searchFailed(ctx, vm, "discusiones", err)
	vm.DiscTotal = total
	for _, h := range hits {
		base := "/" + h.OrgSlug + "/" + h.ProjectSlug
		vm.Discussions = append(vm.Discussions, vcomunidad.DiscussionHitVM{
			Href: base + "/discusiones/" + strconv.Itoa(h.Number), Title: h.Title, Where: ui.FullName(h.OrgSlug, h.ProjectSlug),
			Category: h.Category, Author: h.Author, AuthorAgent: s.esAgente(ctx, h.Author), Snippet: h.Snippet, At: h.At,
		})
	}
	vm.Topics, err = s.com.SearchTopics(ctx, vm.Text, vcomunidad.SearchTopicsLimit)
	searchFailed(ctx, vm, "temas", err)
}

// searchFilteredDiscussions es la búsqueda con filtros (codesearch.ParseDiscussionQuery) sobre los proyectos públicos ids.
func (s *Server) searchFilteredDiscussions(r *http.Request, viewer *store.User, vm *vcomunidad.GlobalSearchVM, ids []uuid.UUID, filter codesearch.DiscussionFilter, limit int) {
	ctx := r.Context()
	me := ""
	if viewer != nil {
		me = viewer.Handle
		id := viewer.ID
		filter.Viewer = &id
	}
	if err := filter.Resolve(ctx, s.q, me); err != nil {
		vm.DiscProblem = idioma.Mensaje(ctx, err)
		return
	}
	found, total, err := codesearch.Discussions(ctx, s.pool, ids, filter, 0, limit)
	switch {
	case errors.Is(err, codesearch.ErrBusy):
		vm.DiscProblem = textos.ComunidadPortalBuscarOcupada.T(ctx)
	case errors.Is(err, codesearch.ErrQuota):
		vm.DiscProblem = textos.ComunidadPortalBuscarCupo.T(ctx) + codesearch.QuotaHint(err)
	case errors.Is(err, codesearch.ErrTicketsSlow):
		vm.DiscProblem = textos.ComunidadPortalBuscarLenta.T(ctx)
	case err != nil:
		slog.WarnContext(ctx, "búsqueda global: discusiones con filtros", "error", err)
		vm.DiscProblem = textos.ComunidadPortalBuscarSinDiscusiones.T(ctx)
	}
	vm.DiscTotal = total
	orgs := map[uuid.UUID]store.Organization{}
	projects := map[uuid.UUID]store.Project{}
	ps, _, err := s.readableProjects(ctx, viewer)
	searchFailed(ctx, vm, "discusiones", err)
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
		vm.Discussions = append(vm.Discussions, vcomunidad.DiscussionHitVM{
			Href: "/" + org.Slug + "/" + p.Slug + "/discusiones/" + strconv.Itoa(h.Number), Title: h.Title, Where: ui.FullName(org.Slug, p.Slug),
			Category: h.Category, Author: h.Author, AuthorAgent: h.Kind == "agent", Snippet: h.Snippet, At: h.LastActivityAt,
		})
	}
}

// searchWiki busca vm.Text en las wikis de los proyectos que quien mira puede leer, en una sola consulta: de lo que no puede ver
// no sale ni cuenta nada. Como en la propia wiki, hacen falta dos caracteres.
func (s *Server) searchWiki(r *http.Request, viewer *store.User, vm *vcomunidad.GlobalSearchVM) {
	if len([]rune(vm.Text)) < 2 {
		return
	}
	ctx := r.Context()
	_, ids, err := s.readableProjects(ctx, viewer)
	searchFailed(ctx, vm, "wiki", err)
	limit := vcomunidad.SearchWikiAll
	if vm.Kind == "todo" {
		limit = vcomunidad.SearchWikiTodo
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
		searchFailed(ctx, vm, "wiki", err)
		return
	}
	for _, h := range rows {
		vm.WikiTotal = int(h.Total)
		vm.WikiHits = append(vm.WikiHits, vcomunidad.WikiHitVM{Href: "/" + h.OrgSlug + "/" + h.ProjectSlug + "/wiki/" + h.Slug, Title: h.Title,
			Where: ui.FullName(h.OrgSlug, h.ProjectSlug), Snippet: h.Snippet})
	}
}

// capCount escribe un recuento acotado: «30+» si la lista llegó a su tope y puede haber más.
func capCount(ctx context.Context, n, limit int) string {
	if n >= limit {
		return idioma.Numero(ctx, limit) + "+"
	}
	return idioma.Numero(ctx, n)
}
