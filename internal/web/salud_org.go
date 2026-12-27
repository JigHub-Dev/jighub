package web

// «Comunidad» de una organización: qué les falta a los proyectos que quien mira mantiene (community.SumOrgHealth).

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) orgHealthPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, &u) {
		s.notFound(w, r)
		return
	}
	all, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		slog.ErrorContext(ctx, "comunidad de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.OrgFNoProjects.T(ctx), textos.OrgFDBFailed.T(ctx))
		return
	}
	all = slices.DeleteFunc(all, func(p store.Project) bool { return p.OrgID != org.ID || p.ArchivedAt.Valid || p.JigdDoubtMs != nil })
	slices.SortFunc(all, func(a, b store.Project) int { return strings.Compare(a.Slug, b.Slug) })
	var list []community.ProjectHealth
	more := false
	for _, p := range all {
		ref := vbase.ProjectRef{Org: org, Project: p}
		if !s.can(ctx, &u, authz.ProjectSettings, ref) {
			continue
		}
		if len(list) == community.OrgHealthMax {
			more = true
			break
		}
		set := s.communitySetOf(ctx, ref, &u)
		if _, err := s.rootInfoOf(ctx, p); err != nil {
			slog.ErrorContext(ctx, "comunidad de la organización", "proyecto", p.ID, "error", err)
			s.fail(w, r, http.StatusServiceUnavailable, textos.OrgFNoProjects.T(ctx), textos.OrgFDBFailed.T(ctx))
			return
		}
		in := community.StandardInput{Description: p.Description, Files: set.Files, Root: set.Root, Topics: p.Topics, DiscussionsOn: p.DiscussionsOn, ProfileRoot: set.ProfileRoot}
		if set.Profile != nil {
			in.ProfileName = org.Slug + "/" + set.Profile.Project.Slug
		}
		if f, err := s.q.GetProjectFacets(ctx, p.ID); err == nil {
			in.License = f.License
		}
		list = append(list, community.NewProjectHealth(org.Slug+"/"+p.Slug, community.StandardsOf(in)))
	}
	health := community.SumOrgHealth(list, more)
	for i, m := range health.Missing {
		health.Missing[i].Label, _ = standardText(ctx, m.Key, m.Label, "")
	}
	for _, p := range health.Projects {
		for i, m := range p.Missing {
			p.Missing[i].Label, _ = standardText(ctx, m.Key, m.Label, "")
		}
	}
	vm := vbase.OrgHealthVM{Org: org, H: health,
		Page: s.pageFor(w, r, u, textos.OrgFCommunityOf.T(ctx, org.Name), "", vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.OrgFCommunityCrumb.T(ctx)})}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vbase.OrgHealthView(vm))
}
