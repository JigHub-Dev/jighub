package web

// Las discusiones de todos los proyectos de una organización que quien mira puede leer, en una sola lista
// (/orgs/{org}/todas-las-discusiones, docs/COMUNIDAD-WEB.md). De un proyecto que no puede leer no sale nada, tampoco en la
// cuenta. Es la misma búsqueda que GET /api/v1/search/discussions?org=.

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

const (
	orgAllDiscPage = 25
	orgAllDiscText = 300 // letras de ?q=
)

// orgAllDiscussionsHref es la dirección de la lista, o vacío si ninguno de los proyectos que quien mira puede leer tiene
// discusiones. projects son los visibles para él, de cualquier organización.
func orgAllDiscussionsHref(org store.Organization, projects []store.Project) string {
	for _, p := range projects {
		if p.OrgID == org.ID && p.DiscussionsOn {
			return "/orgs/" + org.Slug + "/todas-las-discusiones"
		}
	}
	return ""
}

func (s *Server) orgAllDiscussions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	var up *store.User
	if u, logged := s.currentUser(r); logged {
		up = &u
	}
	if s.strongAuthWall(w, r, org, actorOf(up)) {
		return
	}
	if !s.orgShown(ctx, org, up) {
		s.notFound(w, r)
		return
	}
	query := r.URL.Query()
	vm := vtrabajo.OrgAllDiscVM{Org: org, Base: "/orgs/" + org.Slug + "/todas-las-discusiones", Text: strings.TrimSpace(query.Get("q"))}
	if utf8.RuneCountInString(vm.Text) > orgAllDiscText {
		vm.Text = string([]rune(vm.Text)[:orgAllDiscText])
	}
	filter, parseErr := codesearch.ParseDiscussionQuery(vm.Text)
	if parseErr == nil {
		me := ""
		if up != nil {
			me = up.Handle
			viewer := up.ID
			filter.Viewer = &viewer
		}
		parseErr = filter.Resolve(ctx, s.q, me)
	}
	switch query.Get("ver") {
	case "anuncios":
		vm.View, filter.Kind = "anuncios", "anuncio"
	case "sin-responder":
		vm.View, filter.Answered, filter.State = "sin-responder", "no", "abierta"
	}
	page, _ := strconv.Atoi(query.Get("pagina"))
	page = min(max(page, 1), codesearch.MaxTicketDepth/orgAllDiscPage)

	projects, err := s.visibleProjectsOfOrg(ctx, up, org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ErroresHDiscusiones.T(ctx), err.Error())
		return
	}
	byID := map[uuid.UUID]store.Project{}
	var ids []uuid.UUID
	for _, p := range projects {
		if p.OrgID == org.ID {
			byID[p.ID] = p
			ids = append(ids, p.ID)
		}
	}
	var hits []codesearch.DiscussionFound
	var total int
	if parseErr == nil { // con un filtro que no se entiende no se busca: saldría de más
		hits, total, err = codesearch.Discussions(rls.WithOrg(ctx, org.ID), s.pool, ids, filter, (page-1)*orgAllDiscPage, orgAllDiscPage+1)
	}
	switch {
	case parseErr != nil:
		vm.Problem = idioma.Mensaje(ctx, parseErr)
	case errors.Is(err, codesearch.ErrBusy):
		vm.Problem = textos.IssuesDDiscOcupado.T(ctx)
	case errors.Is(err, codesearch.ErrQuota):
		vm.Problem = textos.IssuesDDiscSinTiempo.T(ctx) + " " + codesearch.QuotaHint(err)
	case errors.Is(err, codesearch.ErrTicketsSlow):
		vm.Problem = textos.IssuesDDiscLenta.T(ctx)
	case err != nil:
		slog.ErrorContext(ctx, "discusiones de la organización: no se pudieron leer las de sus proyectos", "error", err)
		vm.Problem = textos.IssuesDDiscNoLeidas.T(ctx)
	}
	more := len(hits) > orgAllDiscPage
	if more {
		hits = hits[:orgAllDiscPage]
	}
	vm.Total = total
	for _, h := range hits {
		ref := vbase.ProjectRef{Org: org, Project: byID[h.Project]}
		vm.Rows = append(vm.Rows, vtrabajo.OrgAllDiscRow{Title: h.Title, Href: ref.Base() + "/discusiones/" + strconv.Itoa(h.Number),
			Project: ref.Project.Slug, Category: h.Category, Author: h.Author, Snippet: h.Snippet,
			Closed: h.State == "cerrada", Answered: h.Answered, At: h.LastActivityAt})
	}
	if page > 1 {
		vm.Prev = vtrabajo.OrgAllDiscHref(vm, vm.View, page-1)
	}
	if more && page < codesearch.MaxTicketDepth/orgAllDiscPage {
		vm.Next = vtrabajo.OrgAllDiscHref(vm, vm.View, page+1)
	}
	vm.Page = s.liteUser(w, r, up, "", textos.IssuesDDiscDe.T(ctx, org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.IssuesDDiscTitulo.T(ctx)})
	current := ""
	if parseErr == nil {
		current = orgAllDiscSaved(vm.Text, vm.View, org.Slug, filter.Org)
	}
	vm.Saved = s.savedViewsBar(r, up, issues.ViewDiscussions, current)
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, vtrabajo.OrgAllDiscussionsPage(vm))
}

// orgAllDiscSaved es la búsqueda que se guardaría: lo escrito, la pestaña como filtros y la organización, para que dé lo
// mismo desde donde se abra. Vacía: se está mirando la lista entera.
func orgAllDiscSaved(text, view, slug, filterOrg string) string {
	if text == "" && view == "" {
		return ""
	}
	terms := []string{}
	if text != "" {
		terms = append(terms, text)
	}
	switch view {
	case "anuncios":
		terms = append(terms, "tipo:anuncio")
	case "sin-responder":
		terms = append(terms, "is:sin-responder", "is:abierta")
	}
	if filterOrg == "" {
		terms = append(terms, "org:"+slug)
	}
	return strings.Join(terms, " ")
}
