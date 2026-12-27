package web

import (
	"context"
	"net/http"
	"strconv"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// Propuestas entre proyectos: `/propuestas` junta lo que espera a la persona (las abiertas de los proyectos donde puede unir) y
// lo que ella propuso, con la misma regla de quién ve qué que /issues (authz.VisibleProjects).

// maxPropGlobalPage acota el salto de una página escrita a mano en la dirección.
const maxPropGlobalPage = 10_000

func (s *Server) propGlobal(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	_ = s.syncProjects(ctx)
	visible, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosProyectos.T(ctx), err.Error())
		return
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosProyectos.T(ctx), err.Error())
		return
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, p := range visible {
		org, ok := orgs[p.OrgID]
		if !ok {
			continue
		}
		refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
		ids = append(ids, p.ID)
	}

	vm := vrevision.PropGlobalVM{Tab: r.URL.Query().Get("ver"), State: r.URL.Query().Get("estado"), Projects: refs}
	if vm.Tab != vrevision.PropTabMine && vm.Tab != vrevision.PropTabAll {
		vm.Tab = vrevision.PropTabReview
	}
	if vm.Tab == vrevision.PropTabReview || (vm.State != proposals.StateMerged && vm.State != proposals.StateClosed) {
		vm.State = proposals.StateOpen
	}
	vm.N, _ = strconv.Atoi(r.URL.Query().Get("pagina"))
	vm.N = min(max(vm.N, 1), maxPropGlobalPage)

	f := proposals.AcrossFilter{Projects: ids, State: vm.State, Me: u.ID, Page: vm.N, Mine: vm.Tab == vrevision.PropTabMine}
	if vm.Tab == vrevision.PropTabReview {
		f.ToReview = true
		if f.Projects, err = s.reviewable(ctx, u, refs, ids); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosPropuestas.T(ctx), err.Error())
			return
		}
	}
	if vm.Items, vm.Total, err = s.props.Across(ctx, f); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosPropuestas.T(ctx), err.Error())
		return
	}
	if vm.Asked, err = s.props.AskedOf(ctx, u.ID, ids); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosPropuestas.T(ctx), err.Error())
		return
	}
	if vm.Auto, err = s.props.AutoMergesAcross(ctx, vm.Items); err != nil {
		s.logErr(r, err) // la lista sale igual, sin la marca
	}
	if vm.Marks, err = s.props.ListMarksAcross(ctx, vm.Items); err != nil {
		s.logErr(r, err) // igual
	}
	lists := s.listRefs(ctx)
	vm.Refs = map[uuid.UUID]templ.Component{}
	lists.load(len(vm.Items), func(n int) (store.Project, string) {
		return refs[vm.Items[n].Project].Project, vm.Items[n].Proposal.Title
	})
	for _, it := range vm.Items {
		vm.Refs[it.Proposal.ID] = lists.beside(refs[it.Project].Project, it.Proposal.Title)
	}
	vm.Pages = (vm.Total + proposals.PerPage - 1) / proposals.PerPage
	vm.Page = s.liteUser(w, r, &u, "mis-propuestas", textos.RevisionPropuestasPropuestas.T(ctx), vbase.Crumb{Label: textos.RevisionPropuestasPropuestas.T(ctx)})
	s.render(w, r, http.StatusOK, vrevision.PropGlobalView(vm))
}

// reviewable son los proyectos con algo pendiente donde la persona puede unir. Un proyecto archivado no une nada.
func (s *Server) reviewable(ctx context.Context, u store.User, refs map[uuid.UUID]vbase.ProjectRef, ids []uuid.UUID) ([]uuid.UUID, error) {
	pending, err := s.props.AwaitingReview(ctx, ids, u.ID)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, id := range pending {
		ref, ok := refs[id]
		if ok && !ref.Project.ArchivedAt.Valid && s.can(ctx, &u, authz.ProjectLand, ref) {
			out = append(out, id)
		}
	}
	return out, nil
}
