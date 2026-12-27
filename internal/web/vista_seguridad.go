package web

// El estado de seguridad de un proyecto y el de una organización (internal/estadoseg, docs/diseno/ESTADO-DE-SEGURIDAD.md).
// Se llega desde las páginas de avisos de dependencias. La política la ve quien lee el proyecto; avisos, hallazgos y claves,
// quien además puede entrar cambios. El de la organización solo trae proyectos en los que puede: de los demás no sale nada.

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/estadoseg"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/seguridad", s.project(s.securityOverviewPage))
		g.HandleFunc("GET /orgs/{org}/seguridad-de-proyectos", s.needUser(s.orgSecurityOverviewPage))
	})
}

func (s *Server) securityReader() estadoseg.Reader {
	return estadoseg.Reader{Q: s.q, Secrets: s.claves != nil, Deps: s.deps, Analysis: s.analysis, Community: s.com}
}

// securityDownload manda el estado como archivo (`?format=csv|json`); con otro formato dice cuáles hay.
func (s *Server) securityDownload(w http.ResponseWriter, r *http.Request, format, name string, rows []estadoseg.ProjectSecurity, value any) {
	var err error
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="seguridad-`+name+`.csv"`)
		err = estadoseg.WriteCSV(w, rows)
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="seguridad-`+name+`.json"`)
		err = json.NewEncoder(w).Encode(value)
	default:
		s.fail(w, r, http.StatusBadRequest, textos.CodigoAnalisisFormatoRaro.T(r.Context()), textos.CodigoAnalisisCSVoJSON.T(r.Context()))
		return
	}
	if err != nil {
		slog.WarnContext(r.Context(), "estado de seguridad: no se pudo mandar", "error", err)
	}
}

func (s *Server) securityOverviewPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := rls.WithOrg(r.Context(), ref.Org.ID)
	w.Header().Set("Cache-Control", "private, no-store") // dice qué está sin arreglar
	target := estadoseg.Target{ID: ref.Project.ID, Name: ref.Org.Slug + "/" + ref.Project.Slug,
		Detail: u != nil && s.can(ctx, u, authz.ProjectLand, ref)}
	var profile *estadoseg.Profile
	if src, ok := s.profileSource(ctx, ref, u); ok {
		profile = &estadoseg.Profile{ID: src.Project.ID, Name: src.Org.Slug + "/" + src.Project.Slug}
	}
	list, err := s.securityReader().Read(ctx, []estadoseg.Target{target}, profile)
	if err != nil {
		s.securityOverviewFail(w, r, ctx, err)
		return
	}
	if format := r.URL.Query().Get("format"); format != "" {
		s.securityDownload(w, r, format, ref.Org.Slug+"-"+ref.Project.Slug, list, list[0])
		return
	}
	vm := vbase.SecurityOverviewVM{Page: s.lite(w, r, ref, u, "seguridad", textos.CodigoAnalisisEstadoSeg.T(r.Context()), vbase.Crumb{Label: textos.CodigoAnalisisEstadoSeg.T(r.Context())}), State: list[0]}
	s.render(w, r, http.StatusOK, vbase.SecurityOverviewView(vm))
}

func (s *Server) securityOverviewFail(w http.ResponseWriter, r *http.Request, ctx context.Context, err error) {
	slog.ErrorContext(ctx, "estado de seguridad", "ruta", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoEstado.T(r.Context()), textos.CodigoAnalisisFalloLectura.T(r.Context()))
}

// orgSecurityOverview lee el estado de los proyectos de la organización cuyo detalle ve u, lo más grave primero. Con ok
// false ya contestó.
func (s *Server) orgSecurityOverview(w http.ResponseWriter, r *http.Request, u store.User) (org store.Organization, rows []estadoseg.ProjectSecurity, ok bool) {
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return org, nil, false
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	w.Header().Set("Cache-Control", "private, no-store")
	var targets []estadoseg.Target
	for _, ref := range refs {
		if !s.can(ctx, &u, authz.ProjectLand, vbase.ProjectRef{Org: org, Project: ref.Project}) {
			continue
		}
		targets = append(targets, estadoseg.Target{ID: ref.Project.ID, Name: org.Slug + "/" + ref.Project.Slug, Detail: true})
	}
	var profile *estadoseg.Profile
	if p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: perfilProject}); err == nil && p.JigdDoubtMs == nil && s.canView(ctx, p, &u) {
		profile = &estadoseg.Profile{ID: p.ID, Name: org.Slug + "/" + p.Slug}
	}
	rows, err := s.securityReader().Read(ctx, targets, profile)
	if err != nil {
		s.securityOverviewFail(w, r, ctx, err)
		return org, nil, false
	}
	// Lo más grave primero; a igualdad, por nombre.
	slices.SortStableFunc(rows, func(a, b estadoseg.ProjectSecurity) int {
		return cmp.Or(cmp.Compare(b.Grave(), a.Grave()), strings.Compare(a.Project, b.Project))
	})
	return org, rows, true
}

func (s *Server) orgSecurityOverviewPage(w http.ResponseWriter, r *http.Request, u store.User) {
	org, rows, ok := s.orgSecurityOverview(w, r, u)
	if !ok {
		return
	}
	if format := r.URL.Query().Get("format"); format != "" {
		s.securityDownload(w, r, format, org.Slug, rows, rows) // la descarga lleva todos
		return
	}
	vm := vbase.OrgSecurityOverviewVM{Slug: org.Slug, Name: org.Name, Rows: rows}
	if len(rows) > deps.MaxOrgProjects {
		vm.Rows, vm.Omitted = rows[:deps.MaxOrgProjects], true
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.CodigoAnalisisEstadoSegDe.T(r.Context(), org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.CodigoAnalisisEstadoSeg.T(r.Context())})
	s.render(w, r, http.StatusOK, vbase.OrgSecurityOverviewView(vm))
}
