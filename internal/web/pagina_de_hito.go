package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// La página de un hito (docs/diseno/HITOS.md): la ve quien ve el proyecto; ordena quien gestiona issues (project.land).

func (s *Server) milestoneDetailPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	state := "open"
	if r.URL.Query().Get("ver") == "cerradas" {
		state = "closed"
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	p := convProject(ref)
	d, err := s.issues.MilestoneDetail(ctx, p, id, state, page)
	if errors.Is(err, issues.ErrMilestone) {
		s.notFound(w, r)
		return
	} else if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadMilestoneFail.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, d.Milestone.Title, vbase.Crumb{Label: textos.IssuesTMilestones.T(r.Context()), Href: ref.Base() + "/hitos"}, vbase.Crumb{Label: d.Milestone.Title})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Active = "hitos"
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm := vtrabajo.MilestoneDetailVM{Page: pg, Perms: s.issuePerms(ctx, u, ref), D: d, Base: ref.Base(), Now: time.Now()}
	if vm.Map, err = s.issues.DepMap(ctx, p, &id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadDepsFail.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	}
	if vm.Proposals, err = s.issues.MilestoneProposals(ctx, p, id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadProposalsFail.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	}
	if vm.Perms.Triage && d.Milestone.State == "open" && d.Milestone.Open+vm.Proposals.Open > 0 {
		all, err := s.issues.Milestones(ctx, p)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadMilestonesFail.T(r.Context()), idioma.Mensaje(ctx, err))
			return
		}
		for _, m := range all {
			if m.State == "open" && m.ID != id {
				vm.Targets = append(vm.Targets, m)
			}
		}
	}
	if d.Milestone.Description != "" {
		vm.Description = s.conv.RenderMarkdown(ctx, p, d.Milestone.Description)
	}
	s.render(w, r, http.StatusOK, vtrabajo.MilestoneDetailView(vm))
}

func (s *Server) milestoneOrder(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	n, _ := strconv.Atoi(r.FormValue("n"))
	back := vtrabajo.MilestoneHref(ref.Base(), id)
	pos, err := s.issues.MoveInMilestone(r.Context(), convProject(ref), id, n, r.FormValue("mover"))
	switch {
	case errors.Is(err, issues.ErrMilestone):
		s.notFound(w, r)
		return
	case errors.Is(err, issues.ErrMilestoneOrderMax):
		s.setFlash(w, "hito-orden-tope")
	case errors.Is(err, issues.ErrNotFound), errors.Is(err, issues.ErrMilestoneMove):
		s.setFlash(w, "hito-orden")
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTSaveOrderFail.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	default: // a la página donde quedó, con la fila a la vista
		back += "?pagina=" + strconv.Itoa(pos/issues.PerPage+1) + "#fila-" + strconv.Itoa(n)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
