package web

// Lo que espera respuesta en los proyectos de una organización que quien mira mantiene (community.MergeAwaiting).

import (
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) orgAwaitingPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, &u) {
		s.notFound(w, r)
		return
	}
	days := community.DefaultAwaitingDays
	if n, err := strconv.Atoi(r.URL.Query().Get("dias")); err == nil && n >= 1 && n <= community.MaxAwaitingDays {
		days = n
	}
	viewer, ok := ctxActor(ctx)
	if !ok {
		viewer = actorOf(&u)
	}
	visible, _, err := s.readableProjects(ctx, &u)
	if err != nil {
		slog.ErrorContext(ctx, "esperan respuesta: no se pudieron leer los proyectos", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEsperaSinLeer.T(ctx), textos.EnjambreAgentesEsperaRecarga.T(ctx))
		return
	}
	visible = slices.DeleteFunc(visible, func(p store.Project) bool { return p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil })
	slices.SortFunc(visible, func(a, b store.Project) int { return strings.Compare(a.Slug, b.Slug) })
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		ids[i] = p.ID
	}
	empty, err := s.com.AwaitingEmptyAmong(ctx, org.ID, ids)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEsperaSinLeer.T(ctx), textos.EnjambreAgentesEsperaRecarga.T(ctx))
		return
	}
	var all []community.ProjectAwaiting
	looked, more := 0, false
	for _, p := range visible {
		if !s.canModerate(ctx, &u, vbase.ProjectRef{Org: org, Project: p}) {
			continue
		}
		if looked == community.OrgAwaitingProjects {
			more = true
			break
		}
		looked++
		may := community.AwaitingMay{Account: &u, Person: true, Empty: empty[p.ID]} // canModerate ya dejó fuera a los agentes
		if !secciones.Off(p, secciones.Wiki) {
			maintains, err := s.wiki.Maintains(ctx, p, wikiWho(&u))
			if err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEsperaSinLeer.T(ctx), textos.EnjambreAgentesEsperaRecarga.T(ctx))
				return
			}
			may.Wiki = maintains
		}
		list, cut, err := s.com.AwaitingReply(ctx, viewer, p, days, may)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAgentesEsperaSinLeer.T(ctx), textos.EnjambreAgentesEsperaRecarga.T(ctx))
			return
		}
		more = more || cut
		for _, x := range list {
			all = append(all, community.ProjectAwaiting{Project: org.Slug + "/" + p.Slug, Awaiting: x})
		}
	}
	all, more = community.MergeAwaiting(all, more)
	vm := vbase.OrgAwaitingVM{Org: org, Days: days, More: more,
		Page: s.pageFor(w, r, u, textos.EnjambreAgentesEsperanEn.T(ctx, org.Name), "", vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.EnjambreAgentesEsperan.T(ctx)})}
	for _, x := range all {
		vm.Rows = append(vm.Rows, vbase.AwaitingReplyRow{Awaiting: x.Awaiting, Href: "/" + x.Project + x.Path, Meta: awaitingMeta(ctx, x.Awaiting)})
		vm.Of = append(vm.Of, x.Project)
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vbase.OrgAwaitingView(vm))
}
