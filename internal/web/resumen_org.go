package web

// /orgs/{org}/resumen: lo de un periodo entre los proyectos de la organización que quien mira puede leer
// (community.OrgPeriodSummary). Es la misma vista para todos: cada uno ve sumado solo lo suyo.

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) orgPeriodPage(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	var up *store.User
	viewer, logged := s.currentUser(r)
	if logged {
		up = &viewer
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, up) {
		s.notFound(w, r)
		return
	}
	vm := vbase.OrgPeriodVM{Org: org, Since: q.Get("desde"), Until: q.Get("hasta")}
	from, to, err := community.PeriodWindow(q.Get("dias"), vm.Since, vm.Until, time.Now())
	switch {
	case errors.Is(err, community.ErrPeriod):
		vm.Problem = "Elige entre 1 y 366 días, o dos fechas con como mucho 366 días entre ellas."
	case vm.Since == "" && vm.Until == "":
		vm.Days = 7
		if n, err := strconv.Atoi(q.Get("dias")); err == nil {
			vm.Days = n
		}
	}
	vm.Page = s.liteUser(w, r, up, "", "Resumen de "+org.Name, vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: "Resumen del periodo"})
	if vm.Problem != "" {
		s.render(w, r, http.StatusBadRequest, vbase.OrgPeriodView(vm))
		return
	}
	all, err := s.authz.VisibleProjects(ctx, actorOf(up))
	if err != nil { // sin la lista, las cifras saldrían a cero como si fueran las de verdad
		slog.ErrorContext(ctx, "resumen de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos armar el resumen", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	var mine []store.Project
	for _, p := range all {
		if p.OrgID == org.ID {
			mine = append(mine, p)
		}
	}
	if vm.Data, err = s.com.OrgPeriodSummary(ctx, org.Slug, mine, from, to); err != nil {
		slog.ErrorContext(ctx, "resumen de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos armar el resumen", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	if serveResponseDownload(w, r, q.Get("formato"), org.Slug, vm.Data.Responses) {
		return
	}
	s.render(w, r, http.StatusOK, vbase.OrgPeriodView(vm))
}
