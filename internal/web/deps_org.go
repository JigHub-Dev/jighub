package web

// Avisos de fallos de toda una organización (internal/deps/org.go, docs/diseno/DEPENDENCIAS.md): los abiertos de sus proyectos
// en los que quien mira puede entrar cambios. De los demás no sale ni se cuenta nada.

import (
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// orgDepsShown es cuántos avisos se pintan; el resto sale por la API.
const orgDepsShown = 200

// OrgDepsVM es el dato de la página.
type OrgDepsVM struct {
	Page
	Slug, Name string
	Severity   string // filtro
	Allowed    int    // proyectos cuyos avisos ve quien mira
	Projects   []OrgDepProject
	Alerts     []OrgDepAlert
	More       bool
	Omitted    bool // hay más proyectos de los que se juntan
}

// OrgDepProject es un proyecto con avisos abiertos.
type OrgDepProject struct {
	Name, Href string
	Count      deps.OrgCount
}

// OrgDepAlert es un aviso con su proyecto.
type OrgDepAlert struct {
	deps.OrgAlert
	In, Href string // el proyecto
}

var orgDepsFilters = []struct{ Value, Query, Label string }{
	{"", "", "Todos"}, {"critical", "?gravedad=critical", "Críticos"}, {"high", "?gravedad=high", "Altos"},
	{"medium", "?gravedad=medium", "Medios"}, {"low", "?gravedad=low", "Bajos"}, {"unknown", "?gravedad=unknown", "Sin clasificar"},
}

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
	vm := OrgDepsVM{Slug: org.Slug, Name: org.Name, Severity: severity}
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
		alerts, err = s.deps.OrgAlerts(ctx, ids, severity, orgDepsShown+1)
	}
	if err != nil {
		slog.ErrorContext(ctx, "avisos de la organización", "org", org.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los avisos", "Vuelve a intentarlo en un momento.")
		return
	}
	for _, c := range counts {
		vm.Projects = append(vm.Projects, OrgDepProject{Name: names[c.Project], Href: hrefs[c.Project], Count: c})
	}
	if len(alerts) > orgDepsShown {
		alerts, vm.More = alerts[:orgDepsShown], true
	}
	for _, a := range alerts {
		vm.Alerts = append(vm.Alerts, OrgDepAlert{OrgAlert: a, In: names[a.Project], Href: hrefs[a.Project]})
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", "Avisos de dependencias de "+org.Name, Crumb{Label: org.Name, Href: "/" + org.Slug}, Crumb{Label: "Avisos de dependencias"})
	s.render(w, r, http.StatusOK, orgDepsView(vm))
}
