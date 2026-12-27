package web

// Avisos de fallos de toda una organización (internal/deps/org.go, docs/diseno/DEPENDENCIAS.md): los abiertos de sus proyectos
// en los que quien mira puede entrar cambios. De los demás no sale ni se cuenta nada.

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) registerOrgDeps(g *http.ServeMux) {
	g.HandleFunc("GET /orgs/{org}/dependencias", s.needUser(s.orgDepsPage))
	g.HandleFunc("GET /orgs/{org}/dependencias/uso", s.needUser(s.orgDepsUsePage))  // deps_uso.go
	g.HandleFunc("GET /orgs/{org}/dependencias/mapa", s.needUser(s.orgDepsMapPage)) // deps_mapa.go
}

func (s *Server) orgDepsPage(w http.ResponseWriter, r *http.Request, u store.User) {
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return
	}
	severity := r.URL.Query().Get("gravedad")
	if !slices.Contains([]string{"", "critical", "high", "medium", "low", "unknown"}, severity) {
		severity = ""
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	vm := vcodigo.OrgDepsVM{Slug: org.Slug, Name: org.Name, Severity: severity}
	names, hrefs := map[uuid.UUID]string{}, map[uuid.UUID]string{}
	var ids []uuid.UUID
	for _, ref := range refs {
		if !s.authz.Can(ctx, actorOf(&u), authz.ProjectLand, authz.ProjectRes(ref.Project)) {
			continue
		}
		if len(ids) >= deps.MaxOrgProjects {
			vm.Omitted = true
			break
		}
		id := ref.Project.ID
		ids = append(ids, id)
		names[id], hrefs[id] = ref.Project.Slug, ref.Base+"/dependencias"
	}
	vm.Allowed = len(ids)
	counts, err := s.deps.OrgCounts(ctx, ids)
	var alerts []deps.OrgAlert
	if err == nil {
		alerts, err = s.deps.OrgAlerts(ctx, ids, severity, vcodigo.OrgDepsShown+1)
	}
	var pending map[uuid.UUID][]string
	if err == nil {
		pending, err = s.deps.Unchecked(ctx, ids)
	}
	if err != nil {
		slog.ErrorContext(ctx, "avisos de la organización", "org", org.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosAvisos.T(ctx), textos.OrgCReintentaMomento.T(ctx))
		return
	}
	for _, id := range ids {
		if ecos := pending[id]; len(ecos) > 0 {
			vm.Unchecked = append(vm.Unchecked, names[id]+" ("+strings.Join(ecos, ", ")+")")
		}
	}
	for _, c := range counts {
		vm.Projects = append(vm.Projects, vcodigo.OrgDepProject{Name: names[c.Project], Href: hrefs[c.Project], Count: c})
	}
	if len(alerts) > vcodigo.OrgDepsShown {
		alerts, vm.More = alerts[:vcodigo.OrgDepsShown], true
	}
	for _, a := range alerts {
		vm.Alerts = append(vm.Alerts, vcodigo.OrgDepAlert{OrgAlert: a, In: names[a.Project], Href: hrefs[a.Project]})
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.OrgCAvisosDepDe.T(ctx, org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.OrgCAvisosDep.T(ctx)})
	s.render(w, r, http.StatusOK, vcodigo.OrgDepsView(vm))
}
