package web

import (
	"context"
	"log/slog"
	"net/url"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// wireChecks crea el servicio de estados de CI, lo conecta con los webhooks (`check.reported`) y registra su API.
// Va después de wireWebhooks.
func (s *Server) wireChecks() {
	s.checks = checks.New(s.pool, s.q)
	s.checks.OnReport = s.bridge.CheckReported
	s.checks.Room = s.space.Fits
	s.api.SetChecks(api.CheckTools{Checks: s.checks})
}

// changeChecks lee los checks de un cambio para la página; un fallo de lectura no tumba la página, pero se dice (unread).
func (s *Server) changeChecks(ctx context.Context, p store.Project, tx uint64, see checks.Sight) (list []checks.Check, unread bool) {
	list, err := s.checks.List(ctx, p.ID, tx, see)
	if err != nil {
		slog.Warn("checks: no se pudieron leer", "tx", tx, "error", err)
		return nil, true
	}
	return list, false
}

// ciTokenHref es el enlace a la pantalla de tokens ya rellenada para una CI externa: «CI de <proyecto>», `project.read`
// (la ruta resuelve el proyecto) y `project.checks`, limitado a este proyecto. Solo a quien tiene `project.checks`: la
// pantalla de tokens ya impide llevar permisos que la persona no tiene. Vacío si no aplica.
func (s *Server) ciTokenHref(ctx context.Context, ref vbase.ProjectRef, u *store.User) string {
	if u == nil || !s.authz.Can(ctx, authz.ActorOf(*u), authz.ProjectChecks, authz.ProjectRes(ref.Project)) {
		return ""
	}
	slug := ref.Org.Slug + "/" + ref.Project.Slug
	return "/ajustes/tokens?" + url.Values{"nombre": {textos.ProyectoAjustesCheckNombreToken.T(ctx, slug)}, "permiso": {string(authz.ProjectRead), string(authz.ProjectChecks)}, "proyecto": {slug}}.Encode()
}
