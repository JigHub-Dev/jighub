package web

import (
	"context"
	"errors"
	"log/slog"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// adoptOrigins registra en jighub el origen de los proyectos que jig dice que son copias y todavía no lo tienen.
func (s *Server) adoptOrigins(ctx context.Context, list jigd.ProjectList) {
	// El original puede ser de otra organización que la de la petición que dispara la sincronización.
	ctx = rls.Maintenance(ctx, "derivados: adoptar las copias hechas fuera de jighub") // idioma: no
	for name, o := range list.Origins {
		if o.Project == "" {
			continue
		}
		rows, err := s.q.ListAllProjects(ctx)
		if err != nil {
			return
		}
		var derived, origin *store.Project
		for i := range rows {
			if rows[i].JigdDoubtMs != nil { // su nombre de jig puede ser hoy otro proyecto
				continue
			}
			switch rows[i].JigdProject {
			case name:
				derived = &rows[i]
			case o.Project:
				origin = &rows[i]
			}
		}
		if derived == nil || origin == nil || derived.OriginProjectID != nil {
			continue
		}
		err = s.com.AdoptOrigin(ctx, *derived, *origin, o.CutTx)
		switch {
		case errors.Is(err, community.ErrSealed):
			slog.Warn("copia de un proyecto que no es público en otra organización: queda privada", "proyecto", name)
			// Por el mismo camino que todo cierre: si jig no contesta queda pendiente.
			if _, err := s.accounts.ApplyVisibility(context.WithoutCancel(authz.AsSystem(ctx)), "", name); err != nil {
				slog.Warn("la copia queda pendiente de cerrar en jig", "proyecto", name, "error", err)
			}
		case err != nil:
			slog.Warn("no se pudo registrar el origen de un derivado", "proyecto", name, "error", err)
		}
	}
}

// Resync vuelve a leer los proyectos de jig y adopta los orígenes de las copias, sin esperar al plazo de la caché. Lo usan las pruebas.
func (s *Server) Resync(ctx context.Context) {
	s.cache.mu.Lock()
	s.cache.remove("sync-projects")
	s.cache.mu.Unlock()
	if err := s.syncProjects(ctx); err != nil {
		slog.Warn("no se pudieron registrar los proyectos de jigd", "error", err)
	}
}
