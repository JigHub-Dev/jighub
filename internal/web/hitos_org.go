package web

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	hoja "jighub/internal/roadmap"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Hitos de una organización (docs/diseno/HITOS-DE-ORGANIZACION.md): los de sus proyectos juntos por título. Los ve quien puede
// leer cada proyecto; los crea, cierra o cambia en varios quien puede tocar hitos (project.land) en cada uno.

func (s *Server) registerOrgHitos(g *http.ServeMux) {
	g.HandleFunc("GET /orgs/{org}/hitos", s.orgMilestonesPage)
	g.HandleFunc("POST /orgs/{org}/hitos", s.needUser(s.orgMilestonesPost))
}

// orgMilestoneScope lee la organización y lo que quien mira puede leer de ella. Si no hay nada que enseñarle, ya respondió.
func (s *Server) orgMilestoneScope(w http.ResponseWriter, r *http.Request, up *store.User) (store.Organization, []hoja.Ref, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return org, nil, false
	}
	actor := actorOf(up)
	if s.strongAuthWall(w, r, org, actor) {
		return org, nil, false
	}
	all, err := s.visibleProjectsOfOrg(r.Context(), up, org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ErroresHHitos.T(r.Context()), err.Error())
		return org, nil, false
	}
	var refs []hoja.Ref
	for _, p := range all {
		if p.ArchivedAt.Valid || p.JigdDoubtMs != nil {
			continue
		}
		refs = append(refs, hoja.Ref{Org: org.Slug, Project: p, Base: vbase.ProjectRef{Org: org, Project: p}.Base()})
	}
	if len(refs) == 0 && !s.authz.Can(rls.WithOrg(r.Context(), org.ID), actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, nil, false
	}
	slices.SortFunc(refs, func(a, b hoja.Ref) int { return strings.Compare(a.Project.Slug, b.Project.Slug) })
	return org, refs, true
}

// writableRefs son los proyectos de refs en los que quien mira puede tocar hitos y tienen los issues encendidos.
func (s *Server) writableRefs(r *http.Request, up *store.User, refs []hoja.Ref) []hoja.Ref {
	if up == nil {
		return nil
	}
	var out []hoja.Ref
	for _, ref := range refs {
		if !ref.Project.IssuesOff && s.authz.Can(r.Context(), actorOf(up), authz.ProjectLand, authz.ProjectRes(ref.Project)) {
			out = append(out, ref)
		}
	}
	return out
}

func (s *Server) orgMilestonesPage(w http.ResponseWriter, r *http.Request) {
	var up *store.User
	if u, logged := s.currentUser(r); logged {
		up = &u
	}
	org, refs, ok := s.orgMilestoneScope(w, r, up)
	if !ok {
		return
	}
	closed := r.URL.Query().Get("estado") == "cerrados"
	state := "open"
	if closed {
		state = "closed"
	}
	list, err := hoja.OrgMilestones(rls.WithOrg(r.Context(), org.ID), s.issues, refs, state, time.Now())
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesTReadMilestonesFail.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm := vtrabajo.OrgMilestonesVM{Slug: org.Slug, Name: org.Name, List: list, Closed: closed}
	for _, ref := range s.writableRefs(r, up, refs) {
		vm.Writable = append(vm.Writable, ref.Project.Slug)
	}
	vm.Page = s.liteUser(w, r, up, "", textos.IssuesTMilestonesOf.T(r.Context(), org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.IssuesTMilestones.T(r.Context())})
	s.render(w, r, http.StatusOK, vtrabajo.OrgMilestonesView(vm))
}

func (s *Server) orgMilestonesPost(w http.ResponseWriter, r *http.Request, u store.User) {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.IssuesTReadFormFail.T(r.Context()), err.Error())
		return
	}
	back := "/orgs/" + org.Slug + "/hitos"
	refuse := func(text string) {
		s.avisoSet(w, "peligro", text)
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
	change := hoja.OrgMilestoneChange{Action: r.PostFormValue("accion"), Title: r.PostFormValue("titulo")}
	switch change.Action {
	case hoja.MilestoneCreate:
		due, desc := r.PostFormValue("fecha"), r.PostFormValue("descripcion")
		change.DueOn, change.Description = &due, &desc
	case hoja.MilestoneEdit:
		due := r.PostFormValue("fecha")
		change.DueOn = &due
	}
	names := r.PostForm["proyecto"]
	if err := change.Check(len(names)); err != nil {
		refuse(idioma.Mensaje(r.Context(), err))
		return
	}
	targets := s.writableRefs(r, &u, refs)
	named := len(names) > 0
	if named {
		targets = slices.DeleteFunc(targets, func(x hoja.Ref) bool { return !slices.Contains(names, x.Project.Slug) })
	}
	if len(targets) == 0 {
		refuse(textos.IssuesTCannotChangeMilestones.T(r.Context()))
		return
	}
	out := hoja.NewMilestoneOutcome()
	hoja.ApplyMilestone(rls.WithOrg(r.Context(), org.ID), s.issues, targets, convActor(u), change, named, &out)
	switch {
	case len(out.Failed) > 0:
		parts := make([]string, 0, len(out.Failed))
		for _, f := range out.Failed {
			parts = append(parts, f.Project+": "+f.Reason(r.Context()))
		}
		s.avisoSet(w, "peligro", textos.IssuesTDoneInProjects.T(r.Context(), len(out.Done))+" "+textos.IssuesTFailedIn.T(r.Context(), strings.Join(parts, " ")))
	default:
		s.avisoSet(w, "ok", textos.IssuesTDoneInProjects.T(r.Context(), len(out.Done)))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
