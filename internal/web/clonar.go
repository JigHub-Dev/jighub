package web

import (
	"context"
	"log/slog"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/politica"
	"jighub/internal/web/vistas/vbase"
)

// cloneWithoutAccount es la orden que copia el proyecto sin cuenta. Vacía si no se puede: interruptor apagado o sin aplicar en
// el servidor, proyecto que no es público o que otra organización no abre, jigd sin exponer, o un tronco que no es el primero
// (jig clona el primero).
func (s *Server) cloneWithoutAccount(ctx context.Context, ref vbase.ProjectRef) string {
	p, server := ref.Project, s.cfg.JigdRemoteURL()
	if server == "" || ref.Trunk != "" || p.Visibility != authz.VisPublic || authz.ProjectRes(p).Closed || p.JigdDoubtMs != nil || accounts.Replaced(p.JigdProject) {
		return ""
	}
	on, err := politica.ReadsApplied(ctx, s.q)
	if err == nil && on {
		on, err = s.accounts.JigPublic(ctx, p.JigdProject)
	}
	if err != nil {
		slog.ErrorContext(ctx, "clonar sin cuenta: no se pudo comprobar", "proyecto", p.JigdProject, "error", err)
		return ""
	}
	if !on {
		return ""
	}
	return onboarding.CloneCommand(s.cfg.BaseURL, server, "/"+ref.Org.Slug+"/"+p.Slug, p.JigdProject)
}
