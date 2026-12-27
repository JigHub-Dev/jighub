package web

import (
	"context"
	"log/slog"

	"jighub/internal/issues"
	"jighub/internal/store"
)

// templateProblems es lo que está mal en una plantilla de issue; nil si vale o no se pudo leer.
func (s *Server) templateProblems(ctx context.Context, p store.Project, tx uint64, rel string) []string {
	data, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, rel, 64<<10+1) // uno más que el tope, para saber si lo pasa
	if err != nil {
		slog.WarnContext(ctx, "plantillas: no se pudo leer", "ruta", rel, "error", err)
		return nil
	}
	return issues.ProblemsIn(ctx, rel, data)
}
